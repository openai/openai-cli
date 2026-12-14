package requestflag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/parser"
)

// UnmarshalYAMLOrJSON decodes YAML or JSON input into v.
//
// Valid JSON uses json.Number for untyped numbers so request schemas retain
// exact decimals, integers, and exponents. Typed destinations retain their
// encoding/json conversions. YAML keeps its existing decoder semantics.
func UnmarshalYAMLOrJSON(data []byte, v any) error {
	// Windows tools may prefix either format with a UTF-8 byte order mark.
	data = bytes.TrimPrefix(data, utf8BOM)
	if json.Valid(data) {
		return unmarshalJSONNumbers(context.Background(), data, v)
	}
	return yaml.Unmarshal(data, v)
}

// UnmarshalRequestObject requires exactly one object for an explicit request file.
// Parser errors can quote private data from the input document.
func UnmarshalRequestObject(data []byte) (map[string]any, error) {
	return UnmarshalRequestObjectContext(context.Background(), data)
}

func UnmarshalRequestObjectContext(ctx context.Context, data []byte) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	invalid := errors.New("--request-file requires one JSON or YAML object")
	if !utf8.Valid(data) {
		return nil, invalid
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	if json.Valid(data) {
		var object map[string]any
		err := unmarshalJSONNumbers(ctx, data, &object)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil || object == nil {
			return nil, invalid
		}
		return object, nil
	}
	// The stream decoder skips empty YAML documents. Count them before decoding.
	file, err := parser.ParseBytes(data, 0)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || len(file.Docs) != 1 || file.Docs[0].Body == nil {
		return nil, invalid
	}
	var object map[string]any
	err = yaml.NewDecoder(bytes.NewReader(nil)).DecodeFromNodeContext(ctx, file.Docs[0].Body, &object)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil || object == nil {
		return nil, invalid
	}
	return object, nil
}

// utf8BOM is U+FEFF encoded as UTF-8.
var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

// unmarshalJSONNumbers receives one valid JSON value. Check duplicate keys
// before decoding: encoding/json otherwise silently keeps the last value,
// unlike the YAML decoder. Use JSON tokens so numeric range and escaped keys
// are interpreted by the same decoder that supplies the request value.
func unmarshalJSONNumbers(ctx context.Context, data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8 in JSON input")
	}
	if err := ValidateSingleJSON(ctx, bytes.NewReader(data)); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := ctx.Err(); err != nil {
		return err
	}
	return decoder.Decode(v)
}

// ValidateSingleJSON requires one JSON value with unique object keys.
// Decoder errors may include private input and must not reach diagnostics.
func ValidateSingleJSON(ctx context.Context, input io.Reader) error {
	decoder := json.NewDecoder(input)
	decoder.UseNumber()
	if err := checkJSONKeys(ctx, decoder); err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after JSON value")
	}
	return ctx.Err()
}

func checkJSONKeys(ctx context.Context, decoder *json.Decoder) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[string]struct{})
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			name := key.(string)
			if _, exists := keys[name]; exists {
				return errors.New("duplicate key in JSON input")
			}
			keys[name] = struct{}{}
			if err := checkJSONKeys(ctx, decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := checkJSONKeys(ctx, decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}
