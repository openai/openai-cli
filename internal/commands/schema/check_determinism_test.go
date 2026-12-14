package schema

import "testing"

func TestSchemaDiagnosticDeterministic(t *testing.T) {
	cases := []string{
		`{"type":"object","title":1,"description":false,"properties":{},"required":[],"additionalProperties":false}`,
		`{"type":"object","properties":{"x":{"type":"string","title":1,"description":false}},"required":["x"],"additionalProperties":false}`,
	}
	for _, data := range cases {
		first := checkSchema(t.Context(), []byte(data))
		if first == nil {
			t.Fatal("expected a schema diagnostic")
		}
		for i := 0; i < 256; i++ {
			next := checkSchema(t.Context(), []byte(data))
			if next == nil || next.Error() != first.Error() {
				t.Fatalf("inconsistent diagnostics: first=%v next=%v", first, next)
			}
		}
	}
}
