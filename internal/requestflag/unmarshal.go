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
	if bytes.Contains(data, []byte("!!str")) {
		return UnmarshalSingleDocument(context.Background(), data, v)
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
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Reject non-objects before allocating a potentially large array.
		if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
			return nil, invalid
		}
		var value any
		err := readSingleJSON(ctx, bytes.NewReader(data), &value)
		object, _ := value.(map[string]any)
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
	err = decodeYAMLNode(ctx, data, file.Docs[0].Body, &object)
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

// unmarshalJSONNumbers receives one valid JSON value. Build fresh untyped
// documents during the duplicate-key check. Keep encoding/json's conversions
// and merge behavior for typed and prepopulated destinations.
func unmarshalJSONNumbers(ctx context.Context, data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8 in JSON input")
	}
	if dst, ok := v.(*any); ok && dst != nil && *dst == nil {
		return readSingleJSON(ctx, bytes.NewReader(data), dst)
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
	return readSingleJSON(ctx, input, nil)
}

func readSingleJSON(ctx context.Context, input io.Reader, dst *any) error {
	decoder := json.NewDecoder(input)
	decoder.UseNumber()
	value, err := readJSONValue(ctx, decoder, dst != nil)
	if err != nil {
		return err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("unexpected data after JSON value")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dst != nil {
		*dst = value
	}
	return nil
}

// Validation alone retains only the keys of open objects. During decoding
// the result map doubles as the set of keys, including keys with null values.
func readJSONValue(ctx context.Context, decoder *json.Decoder, collect bool) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	var value any
	switch token {
	case json.Delim('{'):
		var object map[string]any
		var keys map[string]struct{}
		if collect {
			object = make(map[string]any)
		} else {
			keys = make(map[string]struct{})
		}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			name := key.(string)
			_, exists := object[name]
			if !collect {
				_, exists = keys[name]
				keys[name] = struct{}{}
			}
			if exists {
				return nil, errors.New("duplicate key in JSON input")
			}
			item, err := readJSONValue(ctx, decoder, collect)
			if err != nil {
				return nil, err
			}
			if collect {
				object[name] = item
			}
		}
		if collect {
			value = object
		}
	case json.Delim('['):
		items := []any{}
		for decoder.More() {
			item, err := readJSONValue(ctx, decoder, collect)
			if err != nil {
				return nil, err
			}
			if collect {
				items = append(items, item)
			}
		}
		if collect {
			value = items
		}
	default:
		if collect {
			return token, nil
		}
		return nil, nil
	}
	_, err = decoder.Token()
	return value, err
}
