package requestflag

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestValidateSingleJSON(t *testing.T) {
	require.NoError(t, ValidateSingleJSON(t.Context(), strings.NewReader(" {\"n\":1e999} \n")))
	for _, raw := range []string{"", `{}` + " trailing", `{}[]`, `[{"k":1,"\u006b":2}]`, `{"bad":`} {
		require.Error(t, ValidateSingleJSON(t.Context(), strings.NewReader(raw)))
	}
}

func TestUnmarshalRequestObject(t *testing.T) {
	for _, input := range []string{
		"a: 1\n---\n", "---\n---\na: 1", "model: \"\xff\"", "null", "[]",
	} {
		_, err := UnmarshalRequestObject([]byte(input))
		require.EqualError(t, err, "--request-file requires one JSON or YAML object")
	}
	for _, tc := range []struct {
		data string
		want map[string]any
	}{
		{"\ufeff{\"top_p\":1e-05}", map[string]any{"top_p": json.Number("1e-05")}},
		{"%YAML 1.2\n---\ninput: hello\n", map[string]any{"input": "hello"}},
		{"---\ninput: |\n  ---\n", map[string]any{"input": "---\n"}},
		{"model: &name example\ninput: *name\n", map[string]any{"model": "example", "input": "example"}},
		{"{}", map[string]any{}},
	} {
		got, err := UnmarshalRequestObject([]byte(tc.data))
		require.NoError(t, err)
		require.Equal(t, tc.want, got)
	}
}

func TestUnmarshalYAMLOrJSONExponentNumbers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  any
	}{
		{
			name:  "Python json.dumps small float",
			input: `{"top_p": 1e-05}`,
			want:  map[string]any{"top_p": json.Number("1e-05")},
		},
		{
			name:  "uppercase exponent with explicit sign",
			input: `{"n":2E+3}`,
			want:  map[string]any{"n": json.Number("2E+3")},
		},
		{
			name:  "negative and zero mantissas",
			input: `[-5e-7,0e0,-0E-0]`,
			want:  []any{json.Number("-5e-7"), json.Number("0e0"), json.Number("-0E-0")},
		},
		{
			name:  "top-level number",
			input: `1e-06`,
			want:  json.Number("1e-06"),
		},
		{
			name:  "nested schema keeps fractional exponents",
			input: `{"schema":{"minimum":1e-07,"maximum":1.5e-3}}`,
			want:  map[string]any{"schema": map[string]any{"minimum": json.Number("1e-07"), "maximum": json.Number("1.5e-3")}},
		},
		{
			name:  "strings and keys that look like numbers are unchanged",
			input: `{"1e5":"1e-05","quoted":"a\"1e5\"","escaped":["\\",1e2]}`,
			want: map[string]any{
				"1e5":     "1e-05",
				"quoted":  `a"1e5"`,
				"escaped": []any{`\`, json.Number("1e2")},
			},
		},
		{
			name:  "other JSON numbers retain their text",
			input: `{"unsigned":42,"signed":-42,"fraction":1.5}`,
			want:  map[string]any{"unsigned": json.Number("42"), "signed": json.Number("-42"), "fraction": json.Number("1.5")},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got any
			require.NoError(t, UnmarshalYAMLOrJSON([]byte(tt.input), &got))
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUnmarshalYAMLOrJSONPreservesDecoderRules(t *testing.T) {
	t.Parallel()

	var got any
	assert.Error(t, UnmarshalYAMLOrJSON([]byte(`{"k":1e-05,"k":2}`), &got), "duplicate keys are still rejected")
}

func TestJSONExponentNumbersInFlagValues(t *testing.T) {
	t.Parallel()

	t.Run("map flag", func(t *testing.T) {
		t.Parallel()

		cv := &cliValue[map[string]any]{}
		require.NoError(t, cv.Set(`{"format":{"type":"json_schema","schema":{"type":"number","minimum":1e-07}}}`))
		schema := cv.Get().(map[string]any)["format"].(map[string]any)["schema"].(map[string]any)
		assert.Equal(t, json.Number("1e-07"), schema["minimum"])
	})

	t.Run("repeated object flag", func(t *testing.T) {
		t.Parallel()

		cv := &cliValue[[]map[string]any]{}
		require.NoError(t, cv.Set(`{"type":"function","parameters":{"multipleOf":2E-3}}`))
		parameters := cv.Get().([]map[string]any)[0]["parameters"].(map[string]any)
		assert.Equal(t, json.Number("2E-3"), parameters["multipleOf"])
	})

	t.Run("piped value reformatted for a flag", func(t *testing.T) {
		t.Parallel()

		// formatForFlagSet JSON-encodes piped maps, and encoding/json writes
		// float64(1e-07) as 1e-7 before the flag parses it again.
		flag := &Flag[map[string]any]{Name: "filter", QueryPath: "filter"}
		require.NoError(t, flag.PreParse())
		cmd := &cli.Command{Flags: []cli.Flag{flag}}
		require.NoError(t, ApplyStdinDataToFlags(cmd, map[string]any{"filter": map[string]any{"min": 1e-07}}))
		assert.Equal(t, map[string]any{"min": json.Number("1e-7")}, flag.Get())
	})
}

func TestUnmarshalYAMLOrJSONByteOrderMark(t *testing.T) {
	t.Parallel()

	bom := string(utf8BOM)
	tests := []struct {
		name  string
		input string
		want  any
	}{
		{
			name:  "JSON object",
			input: bom + `{"model":"test-model","input":"test input"}`,
			want:  map[string]any{"model": "test-model", "input": "test input"},
		},
		{
			name:  "YAML mapping keeps its first key",
			input: bom + "model: test-model\ninput: test input\n",
			want:  map[string]any{"model": "test-model", "input": "test input"},
		},
		{
			name:  "JSON array",
			input: bom + `[1,2]`,
			want:  []any{json.Number("1"), json.Number("2")},
		},
		{
			name:  "JSON exponent numbers retain their text",
			input: bom + `{"top_p":1e-05}`,
			want:  map[string]any{"top_p": json.Number("1e-05")},
		},
		{
			name:  "U+FEFF inside a value is content",
			input: `{"text":"a` + bom + `b"}`,
			want:  map[string]any{"text": "a" + bom + "b"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var got any
			require.NoError(t, UnmarshalYAMLOrJSON([]byte(tt.input), &got))
			assert.Equal(t, tt.want, got)
		})
	}

	t.Run("map flag", func(t *testing.T) {
		t.Parallel()

		cv := &cliValue[map[string]any]{}
		require.NoError(t, cv.Set(bom+`{"format":{"type":"text"}}`))
		assert.Equal(t, map[string]any{"format": map[string]any{"type": "text"}}, cv.Get())
	})
}
