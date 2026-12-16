package audio

import (
	"bytes"
	"context"
	"io"
	"mime"
	"net/http"

	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

type audioTextKey struct{}
type audioTextBody struct {
	bytes.Buffer
	present bool
}

// ConfigureText prepares capture because generated audio handlers parse their captured response as JSON even for text
// and subtitles. Retain those bytes while the SDK reads them, without changing
// generated code, the request, or the response consumed by the SDK.
func ConfigureText(root *cli.Command) {
	for _, name := range []string{"audio:transcriptions", "audio:translations"} {
		resource := root.Command(name)
		if resource == nil || resource.Command("create") == nil {
			continue
		}
		command := resource.Command("create")
		if name == "audio:translations" {
			configureFileTranslation(command)
		} else {
			configureTranscriptionHelp(command)
		}
		next := command.Action
		command.Action = func(ctx context.Context, command *cli.Command) error {
			return next(context.WithValue(ctx, audioTextKey{}, &audioTextBody{}), command)
		}
	}
}

func configureTranscriptionHelp(command *cli.Command) {
	for _, flag := range command.Flags {
		switch f := flag.(type) {
		case *requestflag.Flag[string]:
			switch f.Name {
			case "model":
				f.Usage = "Use gpt-transcribe for saved recordings. Legacy Whisper and GPT-4o Transcribe Diarize are scheduled to shut down on February 26, 2027."
			case "language":
				f.Usage = "Set one input language for models that accept it. For gpt-transcribe, repeat --languages for language hints."
			case "response-format":
				f.Usage = "Use json with gpt-transcribe. To print just the transcript, use --transform text --raw-output. Legacy Whisper supports verbose_json for timestamps. GPT-4o Transcribe Diarize supports diarized_json for speaker labels."
			case "prompt":
				f.Usage = "Guide models that accept prompts. For gpt-transcribe, repeat --keyword for words or phrases."
			}
		case *requestflag.Flag[[]string]:
			switch f.Name {
			case "include":
				f.Usage = "Request logprobs on models that support token probabilities."
			case "timestamp-granularity":
				f.Usage = "Request word or segment times with verbose_json on compatible models. gpt-transcribe does not return these timestamps."
			}
		case *requestflag.Flag[any]:
			if f.Name == "chunking-strategy" {
				f.Usage = "Set how compatible models split the recording into chunks."
			}
		case *requestflag.Flag[*bool]:
			if f.Name == "stream" {
				f.Usage = "Stream transcription events on models that support streaming."
			}
		}
	}
}

// CaptureText retains successful transcript text as the SDK consumes its response.
func CaptureText(request *http.Request, next func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	capture, _ := request.Context().Value(audioTextKey{}).(*audioTextBody)
	if capture != nil {
		capture.Reset()
		capture.present = false
	}
	response, err := next(request)
	if err != nil || response == nil || capture == nil || response.Body == nil || response.StatusCode < 200 || response.StatusCode >= 300 {
		return response, err
	}
	kind, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
	switch kind {
	case "text/plain", "text/srt", "text/vtt", "application/x-subrip":
		capture.present = true
		response.Body = &capturedAudioBody{Reader: io.TeeReader(response.Body, capture), Closer: response.Body}
	}
	return response, err
}

type capturedAudioBody struct {
	io.Reader
	io.Closer
}

// TextResult selects captured text only for successful transcription and translation results.
func TextResult(ctx context.Context, operation string, kind transformers.OutputKind) (string, bool) {
	if kind != transformers.OutputResponse ||
		(operation != "(resource) audio.transcriptions > (method) create" && operation != "(resource) audio.translations > (method) create") {
		return "", false
	}
	body, _ := ctx.Value(audioTextKey{}).(*audioTextBody)
	if body == nil || !body.present {
		return "", false
	}
	return body.String(), true
}
