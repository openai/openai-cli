package request

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"

	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// BodyPreview never retains user-defined field names. Report how many fields
// were omitted so an unexpected key cannot silently disappear from the preview.
type BodyPreview struct {
	Fields     map[string]any
	Additional int
}

// RedactedBody projects the serialized request, after input merging, file
// expansion and defaults. Never render raw input or fall back to it on error.
func RedactedBody(cmd *cli.Command, data []byte) (BodyPreview, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return BodyPreview{}, errors.New("expected a request object")
	}
	preview := BodyPreview{Fields: make(map[string]any)}
	secrets := ConfiguredCredentials(cmd.Root(), os.LookupEnv)
	for _, flag := range cmd.Flags {
		field, ok := flag.(requestflag.InRequest)
		if !ok || field.GetBodyPath() == "" {
			continue
		}
		name := field.GetBodyPath()
		if raw, present := fields[name]; present {
			preview.Fields[name] = previewField(name, raw, secrets)
		}
	}
	preview.Additional = len(fields) - len(preview.Fields)
	return preview, nil
}

// Only show known controls of the expected JSON type. A request document
// can put arbitrary strings, objects or arrays even in numeric fields.
func previewField(name string, raw json.RawMessage, secrets []string) any {
	switch raw[0] {
	case 'n':
		return nil
	case '[':
		return "[redacted array]"
	case '{':
		return "[redacted object]"
	case '"':
		if name == "model" && bytes.Equal(raw, []byte(`"`+modeldefaults.Responses+`"`)) && !ContainsCredential(modeldefaults.Responses, secrets) {
			return modeldefaults.Responses
		}
	case 't', 'f':
		switch name {
		case "stream", "store", "background", "parallel_tool_calls", "logprobs":
			return raw[0] == 't'
		}
	default:
		switch name {
		case "max_tokens", "max_completion_tokens", "max_output_tokens", "max_tool_calls",
			"temperature", "top_p", "top_logprobs", "n", "seed", "presence_penalty", "frequency_penalty":
			if !ContainsCredential(string(raw), secrets) {
				return json.Number(raw)
			}
		}
	}
	return "[redacted]"
}
