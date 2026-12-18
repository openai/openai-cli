package requestflag

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestJSONDocumentMatchesUseNumber(t *testing.T) {
	for _, input := range []string{
		`null`, `[]`, `{}`, `-0`, `1e999`, `true`, `"\ud800"`,
		`{"nested":[null,false,[],{},{"\u0061":9007199254740993.125,"x":"\ud83d\udc4d"}],"a":-2.0e-00007}`,
		`{"a":{"x":null},"b":{"x":1},"extra":[[[],null],"hello"]}`,
	} {
		var got, want any
		decoder := json.NewDecoder(strings.NewReader(input))
		decoder.UseNumber()
		require.NoError(t, decoder.Decode(&want))
		require.NoError(t, UnmarshalSingleDocument(t.Context(), []byte(input), &got))
		require.Equal(t, want, got)
		if object, ok := want.(map[string]any); ok {
			fields, err := UnmarshalRequestObject([]byte(input))
			require.NoError(t, err)
			require.Equal(t, object, fields)
		}
	}
	typed := map[string]uint64{"existing": 42}
	require.NoError(t, UnmarshalSingleDocument(t.Context(), []byte(`{"n":18446744073709551615}`), &typed))
	require.Equal(t, map[string]uint64{"existing": 42, "n": 18446744073709551615}, typed)

	// A non-nil interface can hold a caller-owned typed destination.
	fields := map[string]any{"existing": true}
	var target any = &fields
	require.NoError(t, UnmarshalYAMLOrJSON([]byte(`{"n":9007199254740993}`), &target))
	require.Equal(t, map[string]any{"existing": true, "n": json.Number("9007199254740993")}, fields)
}

func TestJSONDocumentNeverPublishesPartialResults(t *testing.T) {
	for _, input := range []string{
		`{"prior":1,"inner":[null,{"duplicate":null,"duplic\u0061te":42}]}`,
		`[{"x":null,"x":false}]`, `{"\ud800":0,"\ufffd":1}`, `{"key":true} []`, `{"a":[1,2,3`,
	} {
		var value any
		require.Error(t, readSingleJSON(t.Context(), strings.NewReader(input), &value))
		require.Nil(t, value)
		require.Error(t, ValidateSingleJSON(t.Context(), strings.NewReader(input)))
	}
	const duplicate = `{"n":2,"\u006e":3}`
	fields := map[string]int{"existing": 1}
	require.Error(t, UnmarshalYAMLOrJSON([]byte(duplicate), &fields))
	require.Equal(t, map[string]int{"existing": 1}, fields)
	_, err := UnmarshalRequestObject([]byte(duplicate))
	require.EqualError(t, err, "--request-file requires one JSON or YAML object")
}

func BenchmarkPipedJSONLargeString(b *testing.B) {
	body := []byte(`{"input":"` + strings.Repeat("a", 8<<20) + `","temperature":1.25}`)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		var v any
		if err := UnmarshalSingleDocument(b.Context(), body, &v); err != nil {
			b.Fatal(err)
		}
	}
}
