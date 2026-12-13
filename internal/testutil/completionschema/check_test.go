package completionschema

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// Both commands have the same flag name and Go type. Name or type matching
// alone cannot detect that their accepted formats belong to different routes.
func TestSchemaRejectsSwappedRules(t *testing.T) {
	speech := &requestflag.Flag[string]{Name: "response-format", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"mp3"`}}}
	transcription := &requestflag.Flag[string]{Name: "response-format", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"json"`}}}
	a := &cli.Command{Name: "speech", Flags: []cli.Flag{speech}}
	b := &cli.Command{Name: "transcription", Flags: []cli.Flag{transcription}}
	root := &cli.Command{Commands: []*cli.Command{a, b}}
	doc := map[string]any{"speech": map[string]any{"enum": []any{"mp3"}}, "transcription": map[string]any{"enum": []any{"json"}}}
	rows := []Source{{Command: a, Flag: speech.Name, Pointers: []string{"#/speech"}}, {Command: b, Flag: transcription.Name, Pointers: []string{"#/transcription"}}}
	if errs := verify(doc, root, rows); len(errs) != 0 {
		t.Fatal(errs)
	}
	speech.Completion, transcription.Completion = transcription.Completion, speech.Completion
	errs := verify(doc, root, rows)
	for _, command := range []string{"speech", "transcription"} {
		if !slices.ContainsFunc(errs, func(err error) bool { return strings.HasPrefix(err.Error(), command+" --response-format: suggestions") }) {
			t.Fatalf("swapped rules were not rejected for %s: %v", command, errs)
		}
	}
	speech.Completion, transcription.Completion = transcription.Completion, speech.Completion
	if errs := verify(doc, root, rows[:1]); len(errs) != 1 || !strings.Contains(errs[0].Error(), "missing schema source") {
		t.Fatalf("missing row: %v", errs)
	}
	doc["speech"] = map[string]any{"enum": []any{"wav"}}
	if errs := verify(doc, root, rows); len(errs) != 1 || !strings.Contains(errs[0].Error(), "speech --response-format: suggestions") {
		t.Fatalf("stale generation: %v", errs)
	}
	speech.Completion.Values = []string{`"wav"`}
	if errs := verify(doc, root, rows); len(errs) != 0 {
		t.Fatal(errs)
	}
}

func TestReferenceSiblingRestrictsClosedChoices(t *testing.T) {
	doc := map[string]any{"formats": map[string]any{"enum": []any{"mp3", "wav"}}}
	for _, s := range []map[string]any{
		{"$ref": "#/formats", "enum": []any{"mp3"}},
		{"$ref": "#/formats", "const": "mp3"},
	} {
		f := &requestflag.Flag[string]{Name: "format", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"mp3"`, `"wav"`}}}
		c := &cli.Command{Name: "speech", Flags: []cli.Flag{f}}
		doc["restricted"] = s
		rows := []Source{{Command: c, Flag: "format", Pointers: []string{"#/restricted"}}}
		if errs := verify(doc, c, rows); len(errs) != 1 || !strings.Contains(errs[0].Error(), "suggestions") {
			t.Fatalf("stale extra choice: %v", errs)
		}
		f.Completion.Values = []string{`"mp3"`}
		if errs := verify(doc, c, rows); len(errs) != 0 {
			t.Fatalf("valid subset: %v", errs)
		}
	}
}

func TestSchemaRejectsValueOutsideStringLength(t *testing.T) {
	flag := &requestflag.Flag[string]{Name: "order", Completion: requestflag.CompletionSpec{
		Domain: requestflag.CompletionClosed, Values: []string{`"asc"`, `"desc"`},
	}}
	command := &cli.Command{Name: "list", Flags: []cli.Flag{flag}}
	doc := map[string]any{
		"schema": map[string]any{"$ref": "#/order", "maxLength": 3},
		"order":  map[string]any{"enum": []any{"asc", "desc", "東西南"}},
	}
	rows := []Source{{Command: command, Flag: flag.Name, Pointers: []string{"#/schema"}}}
	if errs := verify(doc, command, rows); len(errs) != 1 || !strings.Contains(errs[0].Error(), "suggestions") {
		t.Fatalf("stale choices: %v", errs)
	}
	flag.Completion.Values = []string{`"asc"`, `"東西南"`}
	if errs := verify(doc, command, rows); len(errs) != 0 {
		t.Fatalf("valid three-character choices: %v", errs)
	}
}

func TestReferenceSiblingRestrictsTypes(t *testing.T) {
	doc := map[string]any{"mixed": map[string]any{"enum": []any{"hello", 42, 1.5, false}}}
	for _, tc := range []struct {
		types any
		want  []string
	}{
		{"string", []string{`"hello"`}},
		{[]any{"integer", "boolean"}, []string{"42", "false"}},
		{"number", []string{"42", "1.5"}},
	} {
		got, err := evaluate(doc, map[string]any{"$ref": "#/mixed", "type": tc.types}, false, map[string]bool{})
		if err != nil || !slices.Equal(got.values, tc.want) {
			t.Errorf("types %v: got %v, want %v, error %v", tc.types, got.values, tc.want, err)
		}
	}
}

func TestSchemaRejectsUnverifiedContainerChoices(t *testing.T) {
	schemas := []map[string]any{
		{"type": "array", "enum": []any{[]any{42}}, "items": map[string]any{"type": "string"}},
		{"type": "object", "enum": []any{map[string]any{"long": 1}}, "propertyNames": map[string]any{"maxLength": 1}},
	}
	for _, schema := range schemas {
		if _, err := evaluate(nil, schema, false, map[string]bool{}); err == nil {
			t.Errorf("accepted unverified choices from %v", schema)
		}
	}
}

func TestRepeatedArrayLiteralIsOneElement(t *testing.T) {
	operands := []string{`["a"]`, `["b"]`}
	flag := &requestflag.Flag[[]any]{Name: "letter", Completion: requestflag.CompletionSpec{
		Domain: requestflag.CompletionClosed, Values: operands,
	}}
	if err := flag.Set(flag.Name, operands[0]); err != nil {
		t.Fatal(err)
	}
	decoded, err := json.Marshal(flag.Get())
	if err != nil || string(decoded) != `[["a"]]` {
		t.Fatalf("one occurrence must append one element: %s, %v", decoded, err)
	}
	command := &cli.Command{Name: "list", Flags: []cli.Flag{flag}}
	rows := []Source{{Command: command, Flag: flag.Name, Pointers: []string{"#/rule"}}}
	arrays := []any{[]any{"a"}, []any{"b"}}
	container := map[string]any{"type": "array", "enum": arrays}
	constant := map[string]any{"const": []any{"a"}}
	ref := map[string]any{"$ref": "#/arrays"}
	doc := map[string]any{"arrays": container}
	for _, tc := range []struct {
		name      string
		schema    map[string]any
		values    []string
		supported bool
	}{
		{"container enum", container, operands, false},
		{"container const", constant, operands[:1], false},
		{"container enum reference", ref, operands, false},
		{"container enum in anyOf", map[string]any{"anyOf": []any{ref, map[string]any{"type": "null"}}}, operands, false},
		{"container enum in oneOf", map[string]any{"oneOf": []any{ref, map[string]any{"type": "null"}}}, operands, false},
		{"container const in allOf", map[string]any{"allOf": []any{constant}}, operands[:1], false},
		{"nested array item enum", map[string]any{"type": "array", "items": ref}, operands, true},
		{"nested array item const", map[string]any{"type": "array", "items": constant}, operands[:1], true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc["rule"] = tc.schema
			flag.Completion.Values = tc.values
			errs := verify(doc, command, rows)
			if tc.supported {
				if len(errs) > 0 {
					t.Fatal(errs)
				}
			} else if len(errs) != 1 || !strings.Contains(errs[0].Error(), "whole-array") {
				t.Fatalf("expected unsupported whole-array choice: %v", errs)
			}
		})
	}
}

func TestRepeatedArrayBounds(t *testing.T) {
	items := map[string]any{"enum": []any{"a", "b"}}
	doc := map[string]any{"letters": map[string]any{"type": "array", "items": items}}
	for _, tc := range []struct {
		name      string
		bounds    map[string]any
		supported bool
	}{
		{"several occurrences allowed", map[string]any{"minItems": 2}, true},
		{"one occurrence allowed", map[string]any{"maxItems": 1}, true},
		{"no occurrences", map[string]any{"maxItems": 0}, false},
		{"inverted", map[string]any{"minItems": 3, "maxItems": 2}, false},
		{"negative", map[string]any{"minItems": -1}, false},
		{"noninteger", map[string]any{"maxItems": "unbounded"}, false},
		{"unique", map[string]any{"uniqueItems": true}, false},
		{"no uniqueness restriction", map[string]any{"uniqueItems": false}, true},
		{"additional items", map[string]any{"additionalItems": false}, false},
		{"unevaluated items", map[string]any{"unevaluatedItems": false}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, schema := range []map[string]any{{"type": "array", "items": items}, {"$ref": "#/letters"}} {
				for key, value := range tc.bounds {
					schema[key] = value
				}
				got, err := evaluate(doc, schema, true, map[string]bool{})
				// A constraint alongside a reference is not a plain array declaration.
				if tc.supported && schema["$ref"] == nil {
					if err != nil || !slices.Equal(got.values, []string{`"a"`, `"b"`}) {
						t.Fatalf("choices %v: %v", got, err)
					}
				} else if err == nil {
					t.Fatalf("accepted %v from unsupported container %v", got.values, schema)
				}
			}
		})
	}
}

func TestRepeatedArrayItemRestrictions(t *testing.T) {
	flag := &requestflag.Flag[[]string]{Name: "letter", Completion: requestflag.CompletionSpec{
		Domain: requestflag.CompletionClosed, Values: []string{`"a"`, `"b"`},
	}}
	command := &cli.Command{Name: "list", Flags: []cli.Flag{flag}}
	rows := []Source{{Command: command, Flag: flag.Name, Pointers: []string{"#/rule"}}}
	letters := map[string]any{"type": "array", "items": map[string]any{"$ref": "#/alphabet"}}
	doc := map[string]any{
		"letters":  letters,
		"alphabet": map[string]any{"type": "string", "enum": []any{"a", "b"}},
		"alias":    map[string]any{"$ref": "#/letters"},
	}
	restricted := map[string]any{"enum": []any{"a"}}
	for _, tc := range []struct {
		name        string
		rule        map[string]any
		unsupported bool
	}{
		{"inline array with referenced items", letters, false},
		{"referenced array", map[string]any{"$ref": "#/letters"}, false},
		{"nullable array reference", map[string]any{"allOf": []any{doc["alias"], map[string]any{"nullable": true}}}, false},
		{"inherited type with sibling items", map[string]any{"$ref": "#/letters", "items": restricted}, true},
		{"explicit type with sibling items", map[string]any{"$ref": "#/letters", "type": "array", "items": restricted}, true},
		{"chained reference with sibling items", map[string]any{"$ref": "#/alias", "items": restricted}, true},
		{"allOf with sibling items", map[string]any{"allOf": []any{doc["alias"]}, "items": restricted}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc["rule"] = tc.rule
			errs := verify(doc, command, rows)
			if tc.unsupported {
				if len(errs) != 1 || !strings.Contains(errs[0].Error(), "cannot verify items") {
					t.Fatalf("accepted stale b or returned an unrelated error: %v", errs)
				}
			} else if len(errs) != 0 {
				t.Fatal(errs)
			}
		})
	}
}
