package requestflag

import (
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestApplyStdinDataToFlagsWithProvenance(t *testing.T) {
	t.Parallel()

	query := &Flag[string]{Name: "query", QueryPath: "query", DataAliases: []string{"query_alias"}}
	header := &Flag[string]{Name: "header", HeaderPath: "X-Test"}
	explicit := &Flag[string]{Name: "explicit", QueryPath: "explicit"}
	outer := &Flag[map[string]any]{Name: "nested", BodyPath: "nested"}
	inner := &InnerFlag[string]{
		Name:        "nested.value",
		InnerField:  "value",
		DataAliases: []string{"value_alias"},
		OuterFlag:   outer,
	}
	for _, flag := range []*Flag[string]{query, header, explicit} {
		require.NoError(t, flag.PreParse())
	}
	require.NoError(t, outer.PreParse())
	require.NoError(t, explicit.Set("explicit", "trusted"))

	command := &cli.Command{Flags: []cli.Flag{query, header, explicit, outer, inner}}
	var observed []cli.Flag
	err := ApplyStdinDataToFlagsWithProvenance(command, map[string]any{
		"query_alias": "piped query",
		"X-Test":      "piped header",
		"explicit":    "piped override",
		"nested":      map[string]any{"value_alias": "piped nested value"},
	}, func(flag cli.Flag) {
		observed = append(observed, flag)
	})

	require.NoError(t, err)
	require.Equal(t, []cli.Flag{query, header, inner}, observed)
	require.Equal(t, "trusted", explicit.Get())
}

func TestApplyStdinDataToFlagsWithProvenanceDoesNotReportFailedSet(t *testing.T) {
	t.Parallel()

	flag := &Flag[int64]{Name: "count", QueryPath: "count"}
	require.NoError(t, flag.PreParse())
	command := &cli.Command{Flags: []cli.Flag{flag}}
	observed := false

	err := ApplyStdinDataToFlagsWithProvenance(command, map[string]any{"count": "not an integer"}, func(cli.Flag) {
		observed = true
	})

	require.Error(t, err)
	require.False(t, observed)
}

func TestApplyStdinDataToFlagsWithProvenancePreservesExplicitInnerMapField(t *testing.T) {
	t.Parallel()

	outer := &Flag[map[string]any]{Name: "nested", BodyPath: "nested"}
	inner := &InnerFlag[string]{
		Name:       "nested.value",
		InnerField: "value",
		OuterFlag:  outer,
	}
	require.NoError(t, outer.PreParse())
	require.NoError(t, inner.Set("nested.value", "explicit"))
	command := &cli.Command{Flags: []cli.Flag{outer, inner}}
	observed := false

	err := ApplyStdinDataToFlagsWithProvenance(command, map[string]any{
		"nested": map[string]any{"value": "piped"},
	}, func(cli.Flag) {
		observed = true
	})

	require.NoError(t, err)
	require.Equal(t, "explicit", outer.Get().(map[string]any)["value"])
	require.False(t, observed)
}

func TestApplyStdinDataToFlagsWithProvenancePreservesExplicitInnerArrayField(t *testing.T) {
	t.Parallel()

	outer := &Flag[[]map[string]any]{Name: "entries", BodyPath: "entries"}
	inner := &InnerFlag[string]{
		Name:                  "entries.value",
		InnerField:            "value",
		OuterFlag:             outer,
		OuterIsArrayOfObjects: true,
	}
	require.NoError(t, outer.PreParse())
	require.NoError(t, inner.Set("entries.value", "explicit"))
	command := &cli.Command{Flags: []cli.Flag{outer, inner}}
	observed := false

	err := ApplyStdinDataToFlagsWithProvenance(command, map[string]any{
		"entries": map[string]any{"value": "piped"},
	}, func(cli.Flag) {
		observed = true
	})

	require.NoError(t, err)
	require.Equal(t, []map[string]any{{"value": "explicit"}}, outer.Get())
	require.False(t, observed)
}

func TestApplyStdinDataToFlagsWithProvenancePreservesExplicitEmptyCollections(t *testing.T) {
	t.Parallel()

	mapOuter := &Flag[map[string]any]{Name: "nested", BodyPath: "nested"}
	arrayOuter := &Flag[any]{Name: "nested", BodyPath: "nested", InputPolicy: InputPolicyTextStructured}
	tests := []struct {
		name     string
		outer    cli.Flag
		inner    HasOuterFlag
		rawValue string
		expected any
	}{
		{
			name:     "map",
			outer:    mapOuter,
			inner:    &InnerFlag[string]{Name: "nested.value", InnerField: "value", OuterFlag: mapOuter},
			rawValue: `{}`,
			expected: map[string]any{},
		},
		{
			name:     "untyped array",
			outer:    arrayOuter,
			inner:    &InnerFlag[string]{Name: "nested.value", InnerField: "value", OuterFlag: arrayOuter, OuterIsArrayOfObjects: true},
			rawValue: `[]`,
			expected: []any{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			require.NoError(t, test.outer.PreParse())
			if f, ok := test.outer.(*Flag[any]); ok {
				require.NoError(t, (&structuredFlag{Flag: &Flag[string]{Name: "nested-structured"}, target: f}).Set("nested-structured", test.rawValue))
			} else {
				require.NoError(t, test.outer.Set("nested", test.rawValue))
			}
			command := &cli.Command{Flags: []cli.Flag{test.outer, test.inner}}
			observed := false

			err := ApplyStdinDataToFlagsWithProvenance(command, map[string]any{
				"nested": map[string]any{"value": "piped"},
			}, func(cli.Flag) {
				observed = true
			})

			require.NoError(t, err)
			require.Equal(t, test.expected, unwrappedInput(test.outer.Get()))
			require.False(t, observed)
		})
	}
}

func TestPartialQueryReportsOnlyPipedSiblings(t *testing.T) {
	t.Parallel()
	outer := &Flag[map[string]any]{Name: "window", QueryPath: "window", DataAliases: []string{"range"}}
	start := &InnerFlag[int64]{Name: "window.start", InnerField: "start", OuterFlag: outer}
	end := &InnerFlag[int64]{Name: "window.end", InnerField: "end", DataAliases: []string{"until"}, OuterFlag: outer}
	require.NoError(t, start.Set(start.Name, "0"))
	cmd := &cli.Command{Flags: []cli.Flag{outer, start, end}}
	var recorded []cli.Flag
	err := ApplyStdinDataToFlagsWithProvenance(cmd, map[string]any{
		"range": map[string]any{"start": 12, "until": 20},
	}, func(f cli.Flag) { recorded = append(recorded, f) })
	require.NoError(t, err)
	require.Equal(t, map[string]any{"start": int64(0), "end": int64(20)}, outer.Get())
	require.Equal(t, []cli.Flag{end}, recorded)
}
