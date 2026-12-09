package completionschema

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

func TestOneOfUsesAcceptedValuesBeforeDeprecation(t *testing.T) {
	retired := map[string]any{"b": "Use a instead."}
	letters := map[string]any{"enum": []any{"a", "b"}, "x-openai-enum-deprecations": retired}
	ref := map[string]any{"$ref": "#/letters"}
	b := map[string]any{"const": "b"}
	c := map[string]any{"const": "c"}
	nested := map[string]any{"anyOf": []any{ref, map[string]any{"const": "a"}}}
	for _, tc := range []struct {
		name     string
		branches []any
		values   []string
		overlap  bool
	}{
		{"deprecated first", []any{letters, b}, []string{`"a"`, `"b"`}, true},
		{"deprecated second", []any{b, letters}, []string{`"a"`, `"b"`}, true},
		{"deprecated in both", []any{ref, map[string]any{"const": "b", "x-openai-enum-deprecations": retired}}, []string{`"a"`}, true},
		{"nested reference and duplicate member", []any{nested, b}, []string{`"a"`, `"b"`}, true},
		{"disjoint branches", []any{nested, c}, []string{`"a"`, `"c"`}, false},
		{"reference narrowed before overlap", []any{map[string]any{"$ref": "#/letters", "const": "a"}, b}, []string{`"a"`, `"b"`}, false},
		{"narrowed to deprecated member", []any{map[string]any{"$ref": "#/letters", "const": "b"}, c}, []string{`"c"`}, false},
		{"visible in another anyOf branch", []any{map[string]any{"anyOf": []any{ref, b}}, c}, []string{`"a"`, `"b"`, `"c"`}, false},
		{"null with deprecated empty string", []any{map[string]any{"enum": []any{"", nil}, "x-openai-enum-deprecations": map[string]any{"": "retired"}}, c}, []string{"null", `"c"`}, false},
		{"numeric equality", []any{map[string]any{"const": json.Number("1.00")}, map[string]any{"const": json.Number("1e0")}}, []string{"1"}, true},
		{"nested numeric equality", []any{map[string]any{"const": []any{map[string]any{"n": json.Number("1.00")}}}, map[string]any{"const": []any{map[string]any{"n": 1}}}}, []string{`[{"n":1}]`}, true},
		{"distinct JSON types", []any{map[string]any{"const": "1"}, map[string]any{"const": 1}}, []string{`"1"`, "1"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &requestflag.Flag[any]{Name: "choice", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: tc.values}}
			command := &cli.Command{Name: "sample", Flags: []cli.Flag{f}}
			doc := map[string]any{"letters": letters, "rule": map[string]any{"oneOf": tc.branches}}
			errs := verify(doc, command, []Source{{Command: command, Flag: f.Name, Pointers: []string{"#/rule"}}})
			if tc.overlap {
				if len(errs) != 1 || !strings.Contains(errs[0].Error(), "overlapping") {
					t.Fatalf("expected overlapping oneOf branches, got %v", errs)
				}
			} else if len(errs) > 0 {
				t.Fatal(errs)
			}
		})
	}
}
