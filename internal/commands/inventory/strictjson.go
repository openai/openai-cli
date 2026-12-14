package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"

	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// Keep transport failures distinct from malformed JSON, even on the last read.
type pageReader struct {
	ctx    context.Context
	source io.Reader
	err    error
}

func (r *pageReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := r.source.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// Decode validates the value without copying its bytes into the projection.
type ignoredValue struct{}

func (*ignoredValue) UnmarshalJSON([]byte) error { return nil }

func delimiter(dec *json.Decoder, want json.Delim) bool {
	t, err := dec.Token()
	return err == nil && t == want
}

// Keep keys for duplicate detection, but discard unrequested values.
// List records are processed individually regardless of envelope field order.
func readObject(dec *json.Decoder, keep func(string) bool, data func() error) (map[string]json.RawMessage, error) {
	if !delimiter(dec, '{') {
		return nil, errInvalid
	}
	fields := make(map[string]json.RawMessage)
	for dec.More() {
		tok, err := dec.Token()
		name, ok := tok.(string)
		if err != nil || !ok {
			return nil, errInvalid
		}
		if _, exists := fields[name]; exists {
			return nil, errInvalid
		}
		var raw json.RawMessage
		switch {
		case name == "data" && data != nil:
			if err := data(); err != nil {
				return nil, err
			}
		case !keep(name):
			if dec.Decode(&ignoredValue{}) != nil {
				return nil, errInvalid
			}
		default:
			if dec.Decode(&raw) != nil {
				return nil, errInvalid
			}
		}
		fields[name] = raw
	}
	if !delimiter(dec, '}') {
		return nil, errInvalid
	}
	return fields, nil
}

func (f family) recordField(key string) bool {
	if key == "object" || key == f.id || (f.presenceOnly && key == "project_id") {
		return true
	}
	switch f.name {
	case "hosted_tools":
		return slices.Contains(hostedTools, key)
	case "model_permissions":
		return key == "mode" || key == "model_ids"
	case "data_retention":
		return key == "type"
	case "spend_alerts", "spend_limit":
		return key == "threshold_amount" || key == "currency" || key == "interval" || (f.single && key == "enforcement")
	}
	return slices.Contains(f.numbers, key) || slices.Contains(f.tokens, key) ||
		slices.Contains(f.bools, key) || f.enums[key] != "" || (f.name == "groups" && key == "project_id")
}

func decodeEnvelope(body io.Reader, f family, project string, secrets []string, remaining int) (map[string]json.RawMessage, []map[string]any, error) {
	// encoding/json alone silently replaces malformed UTF-8. Validate across reads.
	dec := json.NewDecoder(transform.NewReader(body, encoding.UTF8Validator))
	var items []map[string]any
	var data func() error
	keep := f.recordField
	if !f.single {
		keep = func(key string) bool {
			return key == "object" || key == "has_more" || key == "last_id" || key == "next" ||
				(f.presenceOnly && (key == "first_id" || key == "project_id"))
		}
		data = func() error {
			var err error
			items, err = readRecords(dec, f, project, secrets, remaining)
			return err
		}
	}
	fields, err := readObject(dec, keep, data)
	if err != nil {
		return nil, nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, nil, errInvalid
	}
	return fields, items, nil
}

func readRecords(dec *json.Decoder, f family, project string, secrets []string, remaining int) ([]map[string]any, error) {
	if !delimiter(dec, '[') {
		return nil, errInvalid
	}
	items := []map[string]any{}
	seen := make(map[string]bool)
	for dec.More() {
		if len(items) >= remaining {
			return nil, errLimit
		}
		fields, err := readObject(dec, f.recordField, nil)
		if err != nil {
			return nil, err
		}
		item, err := projectRecord(fields, f, project, secrets)
		if err != nil {
			return nil, err
		}
		id := item[f.id].(string)
		if seen[id] {
			return nil, errInvalid
		}
		seen[id] = true
		items = append(items, item)
	}
	if !delimiter(dec, ']') {
		return nil, errInvalid
	}
	return items, nil
}

func nestedSetting(raw json.RawMessage, key string) (json.RawMessage, error) {
	// The outer decoder already checked syntax, UTF-8 and value boundaries.
	dec := json.NewDecoder(bytes.NewReader(raw))
	fields, err := readObject(dec, func(name string) bool { return name == key }, nil)
	return fields[key], err
}
