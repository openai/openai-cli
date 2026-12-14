package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/openai/openai-cli/internal/modeldefaults"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// FileTranslation belongs to one invocation, including requests supplied through stdin.
type FileTranslation struct {
	path, language, format string
}

func configureFileTranslation(command *cli.Command) {
	command.Usage = "Translate a saved recording. The default language is English."
	command.Flags = append(command.Flags, &requestflag.Flag[string]{
		Name: "target-language", BodyPath: "target_language", InputPolicy: requestflag.InputPolicyText,
		Usage: "Realtime output language code, such as fr or es. Defaults to English.",
	})
	for _, flag := range command.Flags {
		switch f := flag.(type) {
		case *requestflag.Flag[float64]:
			if f.Name == "temperature" {
				f.Usage = "Set the sampling temperature for Whisper (0 to 1)."
			}
		case *requestflag.Flag[string]:
			switch f.Name {
			case "prompt":
				f.Usage = "Guide Whisper with an English prompt."
			case "file":
				f.Usage = "Audio file to translate. Realtime needs a named local recording with an audio extension. Whisper also accepts stdin."
			case "model":
				f.Usage = "Use " + modeldefaults.Translation + " with FFmpeg for saved recordings. The legacy whisper-1 endpoint retires February 26, 2027."
			case "response-format":
				f.Usage = "Realtime supports json (default) and text. Whisper also supports srt, verbose_json, and vtt."
			}
		}
	}
}

// Embed resolves the model before opening the audio file. Only the Realtime
// path delegates the file to FFmpeg. All other models retain their multipart data.
func (f *FileTranslation) Embed(ctx context.Context, cmd *cli.Command, body map[string]any, stdin *request.OnceStdinReader) (map[string]any, error) {
	fields := maps.Clone(body)
	delete(fields, "file")
	embedded, err := request.EmbedRequestFiles(cmd, fields, "body", request.EmbedIOReader, stdin)
	if err != nil {
		return nil, err
	}
	fields = embedded.(map[string]any)
	model, replay, err := request.ReadMultipartScalar(ctx, "model", fields["model"])
	fields["model"] = replay
	if err != nil {
		return nil, errors.Join(err, request.CloseFileUploads(fields))
	}
	// A model file written by a shell usually ends in a single line break.
	// Keep replay intact if the model selects the upload endpoint.
	modelID, _ := model.(string)
	if _, ref := replay.(io.Reader); ref {
		modelID, _ = strings.CutSuffix(modelID, "\n")
		modelID, _ = strings.CutSuffix(modelID, "\r")
	}
	if modelID != modeldefaults.Translation {
		if _, target := fields["target_language"]; cmd.IsSet("target-language") || (target && modelID == "whisper-1") {
			return nil, errors.Join(audioFailure("--target-language requires --model "+modeldefaults.Translation+".", nil), request.CloseFileUploads(fields))
		}
		file, err := request.EmbedRequestFiles(cmd, map[string]any{"file": body["file"]}, "body", request.EmbedIOReader, stdin)
		if err != nil {
			return nil, errors.Join(err, request.CloseFileUploads(fields))
		}
		fields["file"] = file.(map[string]any)["file"]
		return fields, nil
	}

	// The WebSocket upgrade needs headers and query options only.
	err = f.prepare(ctx, body["file"], fields)
	return nil, errors.Join(err, request.CloseFileUploads(fields))
}

func (f *FileTranslation) prepare(ctx context.Context, file any, fields map[string]any) error {
	path, ok := file.(request.FilePathValue)
	if !ok || path == "" || request.IsStdinPath(string(path)) {
		return audioFailure("Realtime translation needs a named audio file. Supply --file recording.wav.", nil)
	}
	f.path, f.language, f.format = string(path), "en", "json"
	for key, value := range fields {
		switch key {
		case "model":
			continue
		case "response_format", "target_language":
			text, replay, err := request.ReadMultipartScalar(ctx, key, value)
			fields[key] = replay
			if err != nil {
				return err
			}
			v, _ := text.(string)
			v = strings.TrimSpace(v)
			if key == "response_format" {
				if v != "json" && v != "text" {
					return audioFailure("Realtime translation supports --response-format json or text. It does not return subtitle timestamps.", nil)
				}
				f.format = v
			} else {
				if audiolive.LanguageName(v) == "" {
					return audioFailure("Choose a supported --target-language code such as en, fr, or es.", nil)
				}
				f.language = v
			}
		default:
			return audioFailure("Realtime translation accepts only file, model, response_format, and target_language. Omit --prompt and --temperature.", nil)
		}
	}
	return nil
}

// Options substitutes a completed translation for the generated HTTP exchange.
// Its normal output handler retains raw text, extraction and machine formats.
func (f FileTranslation) Options(cmd *cli.Command, policy TranslationOptions, options []option.RequestOption) []option.RequestOption {
	if f.path == "" {
		return options
	}
	connection := slices.Concat(policy.DefaultRequestOptions(cmd), []option.RequestOption{option.WithAdminAPIKey("")}, options)
	route := option.WithMiddleware(func(req *http.Request, _ option.MiddlewareNext) (*http.Response, error) {
		ctx, stop := clioutput.DownloadSignalContext(req.Context())
		defer stop()
		text, err := f.translate(ctx, func(ctx context.Context, cfg audiolive.Config) (audiolive.Session, error) {
			session, err := openTranslationSession(ctx, cfg, connection)
			return session, policy.explainAccess(cmd, err, false)
		})
		var interrupted *clioutput.DownloadSignalError
		if errors.As(context.Cause(ctx), &interrupted) {
			return nil, cli.Exit("", interrupted.SignalExitCode())
		}
		if err != nil {
			return nil, err
		}
		kind := "text/plain"
		if f.format == "json" {
			kind = "application/json"
			text, err = json.Marshal(map[string]string{"text": string(text)})
			if err != nil {
				return nil, err
			}
		}
		return &http.Response{
			StatusCode: http.StatusOK, Status: "200 OK", Request: req,
			Header: http.Header{"Content-Type": {kind}}, ContentLength: int64(len(text)),
			Body: io.NopCloser(bytes.NewReader(text)),
		}, nil
	})
	return []option.RequestOption{route, option.WithMaxRetries(0)}
}

func (f FileTranslation) translate(ctx context.Context, connect func(context.Context, audiolive.Config) (audiolive.Session, error)) (text []byte, err error) {
	file, err := audiomedia.OpenCaptureFile(f.path)
	if err != nil {
		return nil, audioFailure(err.Error(), err)
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, audioFailure("Could not close the audio file.", closeErr))
		}
	}()
	var output bytes.Buffer
	result := runTerminalTranslation(ctx, nil, terminalTranslationOptions{
		Config: audiolive.Config{Language: f.language, Model: modeldefaults.Translation},
		File:   file, Connect: connect, TranscriptOnly: &output,
	}, nil)

	if result.Err != nil {
		return nil, result.Err
	}
	if !result.Complete {
		return nil, audioFailure("The service did not finish translating the file.", nil)
	}
	if len(bytes.TrimSpace(output.Bytes())) == 0 {
		return nil, audioFailure("The service returned no translated text. Check the recording and target language.", nil)
	}
	return output.Bytes(), nil
}
