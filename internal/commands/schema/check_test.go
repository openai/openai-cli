package schema

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func withProperty(field string) string {
	return `{"type":"object","properties":{"private-field":` + field + `},"required":["private-field"],"additionalProperties":false}`
}

func TestInlineSchemas(t *testing.T) {
	for _, field := range []string{
		`{"type":["string","null"],"enum":["left","right",null]}`,
		`{"type":["null","boolean"]}`,
		`{"type":"integer","description":"Don't expand @file, https://example.invalid or \\ud800"}`,
		`{"type":"number","title":"\ud83d\udcaf"}`,
		`{"anyOf":[{"type":"string"},{"type":"array","items":{"type":"integer"}}]}`,
		`{"type":"array","items":` + withProperty(`{"type":"boolean"}`) + `}`,
	} {
		data := []byte(withProperty(field))
		original := bytes.Clone(data)
		require.NoError(t, checkSchema(t.Context(), data), field)
		require.Equal(t, original, data)
	}
	// A property called "$ref" is data, never a reference keyword.
	literal := strings.ReplaceAll(withProperty(`{"type":"string"}`), "private-field", "$ref")
	require.NoError(t, checkSchema(t.Context(), []byte(literal)))
}

func TestRejectInvalidSchemasWithoutEchoingValues(t *testing.T) {
	field := withProperty(`{"type":"string"}`)
	for _, tc := range []struct{ name, data, hint string }{
		{"trailing JSON", field + "{}", "one UTF-8"},
		{"YAML", "type: object", "one UTF-8"},
		{"invalid UTF-8", withProperty("{\"type\":\"string\",\"title\":\"\xff\"}"), "UTF-8"},
		{"unpaired surrogate", withProperty(`{"type":"string","title":"\ud800A"}`), "Unicode"},
		{"escaped duplicate", withProperty(`{"type":"number","\u0074ype":"string"}`), "unique"},
		{"deep JSON", strings.Repeat("[", 49) + strings.Repeat("]", 49), "48"},
		{"root union", `{"anyOf":[{"type":"string"}]}`, "root"},
		{"root nullable", `{"type":["object","null"]}`, "root"},
		{"open object", strings.Replace(field, "false", "true", 1), "additionalProperties"},
		{"optional", strings.Replace(field, `["private-field"]`, "[]", 1), "nullable"},
		{"not declared", strings.Replace(field, `["private-field"]`, `["other"]`, 1), "required[0]"},
		{"duplicate required", strings.Replace(field, `["private-field"]`, `["private-field","private-field"]`, 1), "required[1]"},
		{"nested object", withProperty(`{"type":"object","properties":{},"required":[]}`), "required[0]"},
		{"malformed array", withProperty(`{"type":"array","items":[]}`), "items"},
		{"illegal union", withProperty(`{"type":["string","integer"]}`), "type"},
		{"empty alternatives", withProperty(`{"anyOf":[]}`), "anyOf"},
		{"wrong keyword", withProperty(`{"type":"boolean","items":{}}`), "items"},
		{"unknown keyword", withProperty(`{"type":"number","private-key":true}`), "unsupported"},
		{"duplicate enum", withProperty(`{"type":"string","enum":["a","\u0061"]}`), "enum"},
		{"unusable null", withProperty(`{"type":["string","null"],"enum":["a"]}`), "null"},
		{"invalid enum", withProperty(`{"type":"string","enum":[{}]}`), "enum"},
		{"file reference", withProperty(`{"$ref":"file:///private-secret"}`), "$ref"},
		{"remote reference", withProperty(`{"type":"array","items":{"\u0024ref":"https://private-host.invalid"}}`), "$ref"},
		{"relative reference", withProperty(`{"anyOf":[{"$dynamicRef":"private-schema"}]}`), "$dynamicRef"},
		{"local reference", withProperty(`{"$ref":"#"}`), "$ref"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSchema(t.Context(), []byte(tc.data))
			require.ErrorContains(t, err, tc.hint)
			require.NotContains(t, err.Error(), "private-")
		})
	}
}

func TestSchemaBudgetsAndCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, checkSchema(ctx, []byte("{}")), context.Canceled)
	field := `{"type":"integer"}`
	for range 8 {
		field = `{"type":"array","items":` + field + "}"
	}
	data := withProperty(field)
	require.NoError(t, checkSchema(t.Context(), []byte(data)))
	require.ErrorContains(t, checkSchema(t.Context(), []byte(withProperty(data))), "10 schema levels")
	exact := []byte(data + strings.Repeat(" ", maxSchemaBytes-len(data)))
	require.NoError(t, checkSchema(t.Context(), exact))
	require.ErrorContains(t, checkSchema(t.Context(), append(exact, ' ')), "256 KiB")

	enum := func(count, width int) []byte {
		choices := make([]string, count)
		for i := range choices {
			choices[i] = fmt.Sprintf("%q", fmt.Sprintf("%0*d", width, i))
		}
		return []byte(withProperty(`{"type":"string","enum":[` + strings.Join(choices, ",") + "]}"))
	}
	require.NoError(t, checkSchema(t.Context(), enum(1000, 4)))
	require.ErrorContains(t, checkSchema(t.Context(), enum(1001, 4)), "1000")
	require.ErrorContains(t, checkSchema(t.Context(), enum(251, 60)), "15000")
	require.ErrorContains(t, checkSchema(t.Context(), enum(1, 120001)), "120000")
}
