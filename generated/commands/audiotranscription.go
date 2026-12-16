// File generated from our OpenAPI spec by Castiron. See CONTRIBUTING.md for details.

package commands

import (
	"context"
	"fmt"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var audioTranscriptionsCreate = cli.Command{
	Name:    "create",
	Usage:   "Transcribes audio into the input language. Use `gpt-transcribe` for files. The\nlegacy models used for diarization and timestamp examples are scheduled to\n[shut down on February 26, 2027](https://developers.openai.com/api/docs/deprecations).\nThese formats require the indicated legacy models.",
	Suggest: true,
	Flags: []cli.Flag{
		&requestflag.Flag[string]{
			Name:      "file",
			Usage:     "The audio file object (not file name) to transcribe, in one of these formats: flac, mp3, mp4, mpeg, mpga, m4a, ogg, wav, or webm.\nThe request must include enough format metadata for the file to be identified. We recommend an extension-bearing filename and an appropriate content type.\n",
			Required:  true,
			BodyPath:  "file",
			FileInput: true,
		},
		&requestflag.Flag[string]{
			Name:     "model",
			Usage:    "Use `gpt-transcribe` for [file transcription](https://developers.openai.com/api/docs/guides/transcription).\nFor speaker labels, `gpt-4o-transcribe-diarize` requires `diarized_json`.\nFor word or segment timestamps, `whisper-1` requires `verbose_json`.\nBoth legacy models are scheduled to shut down on February 26, 2027.\n",
			Required: true,
			BodyPath: "model",
		},
		&requestflag.Flag[any]{
			Name:     "chunking-strategy",
			Usage:    "Controls how the audio is cut into chunks. When set to `\"auto\"`, the server first normalizes loudness and then uses voice activity detection (VAD) to choose boundaries. `server_vad` object can be provided to tweak VAD detection parameters manually. If unset, the audio is transcribed as a single block. Required when using `gpt-4o-transcribe-diarize` for inputs longer than 30 seconds. ",
			BodyPath: "chunking_strategy",
		},
		&requestflag.Flag[[]string]{
			Name:     "include",
			Usage:    "Include `logprobs` to return token log probabilities with `response_format=json`.\nSupported by `gpt-transcribe` and the legacy `gpt-4o-transcribe` and\n`gpt-4o-mini-transcribe` models, including `gpt-4o-mini-transcribe-2025-12-15`.\nDiarization does not support this option.\n",
			BodyPath: "include",
		},
		&requestflag.Flag[[]string]{
			Name:     "keyword",
			Usage:    "Words or phrases to guide transcription of the input audio. Supported by `gpt-transcribe`.\n",
			BodyPath: "keywords",
		},
		&requestflag.Flag[[]string]{
			Name:     "known-speaker-name",
			Usage:    "Optional list of speaker names that correspond to the audio samples provided in `known_speaker_references[]`. Each entry should be a short identifier (for example `customer` or `agent`). Up to 4 speakers are supported.\n",
			BodyPath: "known_speaker_names",
		},
		&requestflag.Flag[[]string]{
			Name:     "known-speaker-reference",
			Usage:    "Optional list of audio samples (as [data URLs](https://developer.mozilla.org/en-US/docs/Web/HTTP/Basics_of_HTTP/Data_URLs)) that contain known speaker references matching `known_speaker_names[]`. Each sample must be between 2 and 10 seconds, and can use any of the same input audio formats supported by `file`.\n",
			BodyPath: "known_speaker_references",
		},
		&requestflag.Flag[string]{
			Name:     "language",
			Usage:    "The language of the input audio in [ISO-639-1](https://en.wikipedia.org/wiki/List_of_ISO_639-1_codes)\nformat for models that accept a single language hint. For `gpt-transcribe`,\nuse `languages` instead. Do not send both fields.\n",
			BodyPath: "language",
		},
		&requestflag.Flag[[]string]{
			Name:     "languages",
			Usage:    "Possible languages of the input audio, in [ISO-639-1](https://en.wikipedia.org/wiki/List_of_ISO_639-1_codes) format. Supported by `gpt-transcribe`.\n",
			BodyPath: "languages",
		},
		&requestflag.Flag[string]{
			Name:     "prompt",
			Usage:    "An optional text to guide the model's style or continue a previous audio segment. The [prompt](https://developers.openai.com/api/docs/guides/speech-to-text#prompting) should match the audio language. This field is not supported when using `gpt-4o-transcribe-diarize`.\n",
			BodyPath: "prompt",
		},
		&requestflag.Flag[string]{
			Name:     "response-format",
			Usage:    "Use `json` with `gpt-transcribe`. This model does not support\n`verbose_json` or `diarized_json`. Legacy `whisper-1` also supports `text`, `srt`,\n`verbose_json` and `vtt`. The legacy `gpt-4o-transcribe` and `gpt-4o-mini-transcribe`\nmodels support `json`. For `gpt-4o-transcribe-diarize`, use `json`, `text`, or\n`diarized_json`. Only `diarized_json` returns speaker annotations.\n",
			Default:  "json",
			BodyPath: "response_format",
		},
		&requestflag.Flag[*bool]{
			Name:     "stream",
			Usage:    "If set to true, the model response data will be streamed to the client\nas it is generated using [server-sent events](https://developer.mozilla.org/en-US/docs/Web/API/Server-sent_events/Using_server-sent_events#Event_stream_format).\nSee the [Streaming section of the Speech-to-Text guide](https://developers.openai.com/api/docs/guides/speech-to-text?lang=curl#streaming)\nfor more information.\n\nNote: Streaming is not supported for the `whisper-1` model and will be ignored.\n",
			Default:  requestflag.Ptr[bool](false),
			BodyPath: "stream",
		},
		&requestflag.Flag[float64]{
			Name:     "temperature",
			Usage:    "The sampling temperature, between 0 and 1. Higher values like 0.8 will make the output more random, while lower values like 0.2 will make it more focused and deterministic. If set to 0, the model will use [log probability](https://en.wikipedia.org/wiki/Log_probability) to automatically increase the temperature until certain thresholds are hit.\n",
			Default:  0,
			BodyPath: "temperature",
		},
		&requestflag.Flag[[]string]{
			Name:     "timestamp-granularity",
			Usage:    "The timestamp granularities to populate for this transcription. `response_format` must be set `verbose_json` to use timestamp granularities. Either or both of these options are supported: `word`, or `segment`. Note: There is no additional latency for segment timestamps, but generating word timestamps incurs additional latency.\nThis option is not available for `gpt-4o-transcribe-diarize`.\n",
			Default:  []string{"segment"},
			BodyPath: "timestamp_granularities",
		},
		&requestflag.Flag[int64]{
			Name:  "max-items",
			Usage: "The maximum number of items to return (use -1 for unlimited).",
		},
	},
	Action:          handleAudioTranscriptionsCreate,
	HideHelpCommand: true,
}

func handleAudioTranscriptionsCreate(ctx context.Context, cmd *cli.Command) error {
	client := openai.NewClient(getDefaultRequestOptions(cmd)...)
	unusedArgs := cmd.Args().Slice()

	if len(unusedArgs) > 0 {
		return fmt.Errorf("Unexpected extra arguments: %v", unusedArgs)
	}

	options, err := flagOptions(
		cmd,
		apiquery.NestedQueryFormatBrackets,
		apiquery.ArrayQueryFormatBrackets,
		MultipartFormEncoded,
		false,
	)
	if err != nil {
		return err
	}

	params := openai.AudioTranscriptionNewParams{}

	format := cmd.Root().String("format")
	explicitFormat := cmd.Root().IsSet("format")
	transform := cmd.Root().String("transform")
	if streamFlagValue, _ := cmd.Value("stream").(*bool); streamFlagValue != nil && *streamFlagValue {
		stream := client.Audio.Transcriptions.NewStreaming(ctx, params, options...)
		maxItems := int64(-1)
		if cmd.IsSet("max-items") {
			maxItems = cmd.Value("max-items").(int64)
		}
		return ShowJSONIterator(stream, maxItems, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) audio.transcriptions > (method) create",
			OutputKind:     outputStreamEvent,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "audio:transcriptions create",
			Transform:      transform,
		})
	} else {
		var res []byte
		options = append(options, option.WithResponseBodyInto(&res))
		_, err = client.Audio.Transcriptions.New(ctx, params, options...)
		if err != nil {
			return err
		}

		obj := gjson.ParseBytes(res)
		return ShowJSON(obj, ShowJSONOpts{
			Context:        ctx,
			Operation:      "(resource) audio.transcriptions > (method) create",
			OutputKind:     outputResponse,
			ExplicitFormat: explicitFormat,
			Format:         format,
			RawOutput:      cmd.Root().Bool("raw-output"),
			Title:          "audio:transcriptions create",
			Transform:      transform,
		})
	}
}
