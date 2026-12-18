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
	var fields map[string]previewValue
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
		if value, present := fields[name]; present {
			preview.Fields[name] = value.redacted(name, secrets)
		}
	}
	preview.Additional = len(fields) - len(preview.Fields)
	return preview, nil
}

// The JSON decoder passes a view of each complete field. Keep only its type
// and the small subset of literals that can appear in a preview. In particular
// never clone a whole prompt, array or file payload just to discard it.
type previewValue struct {
	kind    byte
	literal string
}

func (v *previewValue) UnmarshalJSON(raw []byte) error {
	*v = previewValue{kind: raw[0]}
	switch v.kind {
	case '"':
		if bytes.Equal(raw, []byte(`"`+modeldefaults.Responses+`"`)) {
			v.literal = modeldefaults.Responses
		}
	case '[', '{', 'n', 't', 'f':
	default:
		// Preserve the exact spelling, including any decimal or exponent.
		v.literal = string(raw)
	}
	return nil
}

// Only show known controls of the expected JSON type. A request document
// can put arbitrary strings, objects or arrays even in numeric fields.
func (v previewValue) redacted(name string, secrets []string) any {
	switch v.kind {
	case 'n':
		return nil
	case '[':
		return "[redacted array]"
	case '{':
		return "[redacted object]"
	case '"':
		if name == "model" && v.literal == modeldefaults.Responses && !ContainsCredential(modeldefaults.Responses, secrets) {
			return modeldefaults.Responses
		}
	case 't', 'f':
		switch name {
		case "stream", "store", "background", "parallel_tool_calls", "logprobs":
			return v.kind == 't'
		}
	default:
		switch name {
		case "max_tokens", "max_completion_tokens", "max_output_tokens", "max_tool_calls",
			"temperature", "top_p", "top_logprobs", "n", "seed", "presence_penalty", "frequency_penalty":
			if !ContainsCredential(v.literal, secrets) {
				return json.Number(v.literal)
			}
		}
	}
	return "[redacted]"
}
