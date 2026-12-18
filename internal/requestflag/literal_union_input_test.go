package requestflag

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestUntypedCollectionLiteralFallback(t *testing.T) {
	// YAML rejects content immediately after the document end marker.
	const identifier = "...suffix"
	scalar := &Flag[any]{Name: "value", InputPolicy: InputPolicyTyped}
	require.Error(t, scalar.Set("value", identifier))

	repeated := &Flag[[]any]{Name: "item", InputPolicy: InputPolicyTyped}
	require.NoError(t, repeated.Set("item", identifier))
	require.Error(t, repeated.Set("item", "{broken"))
	require.Equal(t, []any{identifier}, repeated.Get())
}

func TestUntypedStdinKeepsTypesAndProvenance(t *testing.T) {
	values := []any{"a: b", "null", `[{"x":1}]`, "@local-file", nil, true, float64(42), []any{"one", "two"}, map[string]any{"key": "value"}}
	for _, value := range values {
		t.Run(fmtValue(value), func(t *testing.T) {
			flag := &Flag[any]{Name: "query", QueryPath: "query", InputPolicy: InputPolicyTextStructured}
			var recorded []cli.Flag
			require.NoError(t, ApplyStdinDataToFlagsWithProvenance(&cli.Command{Flags: []cli.Flag{flag}}, map[string]any{"query": value}, func(f cli.Flag) { recorded = append(recorded, f) }))
			require.Equal(t, value, flag.Get())
			require.Equal(t, []cli.Flag{flag}, recorded)
		})
	}
}

func TestUntypedInnerStdinKeepsTypesAndPrecedence(t *testing.T) {
	for _, value := range []any{"a: b", "null", nil, true, float64(42), []any{"x"}, map[string]any{"x": "y"}} {
		t.Run(fmtValue(value), func(t *testing.T) {
			outer := &Flag[map[string]any]{Name: "settings", BodyPath: "settings"}
			inner := &InnerFlag[any]{Name: "settings.value", InnerField: "value", OuterFlag: outer, InputPolicy: InputPolicyTextStructured}
			var recorded []cli.Flag
			require.NoError(t, ApplyStdinDataToFlagsWithProvenance(&cli.Command{Flags: []cli.Flag{outer, inner}}, map[string]any{"settings": map[string]any{"value": value}}, func(f cli.Flag) { recorded = append(recorded, f) }))
			require.Equal(t, value, outer.Get().(map[string]any)["value"])
			require.Equal(t, []cli.Flag{inner}, recorded)
		})
	}
}

func fmtValue(value any) string { return fmt.Sprintf("%T:%v", value, value) }

func TestPipedInnerFieldDoesNotOverrideExplicitLiteral(t *testing.T) {
	outer := &Flag[any]{Name: "settings", BodyPath: "settings", InputPolicy: InputPolicyTextStructured}
	inner := &InnerFlag[string]{Name: "settings.value", InnerField: "value", OuterFlag: outer}
	require.NoError(t, outer.Set("settings", "literal"))
	var recorded []cli.Flag
	require.NoError(t, ApplyStdinDataToFlagsWithProvenance(&cli.Command{Flags: []cli.Flag{outer, inner}}, map[string]any{"settings": map[string]any{"value": "piped"}}, func(f cli.Flag) { recorded = append(recorded, f) }))
	require.Equal(t, "literal", outer.Get())
	require.Empty(t, recorded)
}

func nestedDocumentFlag[T any]() *InnerFlag[T] {
	return &InnerFlag[T]{Name: "settings.value", InnerField: "value", DataAliases: []string{"alias"}}
}

func TestNestedDocumentTypesAndProvenance(t *testing.T) {
	for _, tc := range []struct {
		name    string
		field   HasOuterFlag
		value   any
		want    any
		invalid bool
	}{
		{"quoted boolean as text", nestedDocumentFlag[string](), "false", "false", false},
		{"quoted null", nestedDocumentFlag[*string](), "null", Ptr("null"), false},
		{"null", nestedDocumentFlag[*string](), nil, (*string)(nil), false},
		{"null integer", nestedDocumentFlag[*int64](), nil, (*int64)(nil), false},
		{"quoted null integer", nestedDocumentFlag[*int64](), "null", nil, true},
		{"null float", nestedDocumentFlag[*float64](), nil, (*float64)(nil), false},
		{"quoted null float", nestedDocumentFlag[*float64](), "null", nil, true},
		{"null non-nullable number", nestedDocumentFlag[int64](), nil, nil, true},
		{"malformed boolean", nestedDocumentFlag[bool](), "sk-synthetic-private-marker", nil, true},
		{"quoted integer", nestedDocumentFlag[*int64](), "42", nil, true},
		{"quoted float", nestedDocumentFlag[float64](), "1.2", nil, true},
		{"boolean", nestedDocumentFlag[*bool](), false, Ptr(false), false},
		{"quoted boolean", nestedDocumentFlag[*bool](), "false", nil, true},
		{"numeric boolean", nestedDocumentFlag[bool](), 1, nil, true},
		{"array of objects", nestedDocumentFlag[[]map[string]any](), []any{map[string]any{"key": "null"}}, []map[string]any{{"key": "null"}}, false},
		{"object as text", nestedDocumentFlag[map[string]any](), "{}", nil, true},
		{"array", nestedDocumentFlag[[]string](), []any{"null", "false"}, []string{"null", "false"}, false},
		{"array as text", nestedDocumentFlag[[]string](), `["x"]`, nil, true},
		{"non-string array item", nestedDocumentFlag[[]string](), []any{false}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			outer := &Flag[map[string]any]{Name: "settings", BodyPath: "settings"}
			tc.field.SetOuterFlag(outer)
			var recorded []cli.Flag
			data := map[string]any{"settings": map[string]any{"alias": tc.value}}
			err := ApplyStdinDataToFlagsWithProvenance(&cli.Command{Flags: []cli.Flag{outer, tc.field}}, data, func(f cli.Flag) { recorded = append(recorded, f) })
			if tc.invalid {
				var invalid *StdinValueError
				require.ErrorAs(t, err, &invalid)
				require.Equal(t, "settings.value", invalid.FlagName())
				require.NotContains(t, err.Error(), "private-marker")
				require.False(t, outer.IsSet())
				require.Empty(t, recorded)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, outer.Get().(map[string]any)["value"])
			require.Equal(t, []cli.Flag{tc.field}, recorded)
		})
	}
}
