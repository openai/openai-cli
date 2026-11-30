package requestflag

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestJSONNumbersTypedDestinations(t *testing.T) {
	_, err := decodeStructuredOperand("123", reflect.TypeFor[*string](), "text")
	require.Error(t, err, "JSON numbers must not become strings")
	var integers []int64
	require.NoError(t, UnmarshalYAMLOrJSON([]byte(`[9007199254740993,-42]`), &integers))
	require.Equal(t, []int64{9007199254740993, -42}, integers)
	var floats []float64
	require.NoError(t, UnmarshalYAMLOrJSON([]byte(`[1e-7,2.5]`), &floats))
	require.Equal(t, []float64{1e-7, 2.5}, floats)
	var object map[string]any
	require.NoError(t, UnmarshalYAMLOrJSON([]byte(`{"const":9007199254740993.0}`), &object))
	require.Equal(t, json.Number("9007199254740993.0"), object["const"])

	// Parsed query collections still use their declared scalar types, including aliases.
	integerFlag := &Flag[[]int64]{Name: "ids", QueryPath: "ids", DataAliases: []string{"id_values"}}
	floatFlag := &Flag[[]float64]{Name: "scores", QueryPath: "scores"}
	require.NoError(t, integerFlag.PreParse())
	require.NoError(t, floatFlag.PreParse())
	command := &cli.Command{Flags: []cli.Flag{integerFlag, floatFlag}}
	var data map[string]any
	require.NoError(t, UnmarshalYAMLOrJSON([]byte(`{"id_values":[9007199254740993,-42],"scores":[1e-7,2.5]}`), &data))
	require.NoError(t, ApplyStdinDataToFlags(command, data))
	require.Equal(t, integers, integerFlag.Get())
	require.Equal(t, floats, floatFlag.Get())
}

func TestJSONNumbersValidation(t *testing.T) {
	for _, input := range []string{
		`{"key":1,"key":2}`, `{"key":1,"\u006bey":2}`,
		`{"nested":[{"key":1,"key":2}]}`, "{\"key\":\"\xff\"}",
	} {
		var value any
		require.Error(t, UnmarshalYAMLOrJSON([]byte(input), &value), "%q", input)
		_, err := UnmarshalRequestObject([]byte(input))
		require.Error(t, err, "%q", input)
	}
	for _, input := range []string{`{"a":{"key":1},"b":{"key":2}}`, `[{"key":1},{"key":2}]`} {
		var value any
		require.NoError(t, UnmarshalYAMLOrJSON([]byte(input), &value))
	}
	var yamlObject any
	require.NoError(t, UnmarshalYAMLOrJSON([]byte("value: &value 1.5\nalias: *value\ninteger: 42\n"), &yamlObject))
	require.Equal(t, map[string]any{"value": 1.5, "alias": 1.5, "integer": uint64(42)}, yamlObject)
}

func TestJSONIntegerBoundary(t *testing.T) {
	for _, tc := range []struct {
		input   string
		want    int64
		invalid bool
	}{
		{"1e0", 1, false}, {"1.0", 1, false}, {"10e-1", 1, false}, {"0.0100e2", 1, false},
		{"100e1", 1000, false}, {"9007199254740993.0", 9007199254740993, false},
		{"9223372036854775807.0", 9223372036854775807, false},
		{"-9223372036854775808e0", -9223372036854775808, false},
		{"0e999999999999999999999999999", 0, false}, {"-0.0e-999999999999999999999999", 0, false},
		{"1.1", 0, true}, {"9007199254740993.1", 0, true}, {"1e-400", 0, true},
		{"1e400", 0, true}, {"9223372036854775808", 0, true}, {"-9223372036854775809", 0, true},
		{"1e999999999999999999999999999", 0, true}, {"1e-999999999999999999999999999", 0, true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			flag := &Flag[int64]{Name: "value", QueryPath: "value", Default: 7}
			err := ApplyStdinDataToFlags(&cli.Command{Flags: []cli.Flag{flag}}, map[string]any{"value": json.Number(tc.input)})
			if tc.invalid {
				require.Error(t, err)
				require.False(t, flag.IsSet())
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.want, flag.Get())
			}
		})
	}
	pointer := &Flag[*int64]{Name: "value", QueryPath: "value"}
	require.NoError(t, ApplyStdinDataToFlags(&cli.Command{Flags: []cli.Flag{pointer}}, map[string]any{"value": json.Number("1.0")}))
	require.Equal(t, Ptr(int64(1)), pointer.Get())
	collection := &Flag[[]int64]{Name: "value", QueryPath: "value"}
	require.NoError(t, ApplyStdinDataToFlags(&cli.Command{Flags: []cli.Flag{collection}}, map[string]any{"value": []any{json.Number("1e0"), json.Number("9007199254740993.0")}}))
	require.Equal(t, []int64{1, 9007199254740993}, collection.Get())
	// Numeric-looking strings and untyped values retain their existing rules.
	text := &Flag[int64]{Name: "value", QueryPath: "value"}
	require.Error(t, ApplyStdinDataToFlags(&cli.Command{Flags: []cli.Flag{text}}, map[string]any{"value": "1.0"}))
	untyped := &Flag[any]{Name: "value", QueryPath: "value", InputPolicy: InputPolicyTyped}
	require.NoError(t, ApplyStdinDataToFlags(&cli.Command{Flags: []cli.Flag{untyped}}, map[string]any{"value": json.Number("1.0")}))
	require.Equal(t, json.Number("1.0"), untyped.Get())
}

func TestJSONNestedIntegerBoundary(t *testing.T) {
	for _, nullable := range []bool{false, true} {
		outer := &Flag[map[string]any]{Name: "outer", BodyPath: "outer"}
		var inner cli.Flag = &InnerFlag[int64]{Name: "outer.seconds", OuterFlag: outer, InnerField: "seconds", DataAliases: []string{"duration"}}
		var want any = int64(3600)
		if nullable {
			inner = &InnerFlag[*int64]{Name: "outer.seconds", OuterFlag: outer, InnerField: "seconds", DataAliases: []string{"duration"}}
			want = Ptr(int64(3600))
		}
		cmd := &cli.Command{Flags: []cli.Flag{outer, inner}}
		require.NoError(t, ApplyStdinDataToFlags(cmd, map[string]any{"outer": map[string]any{"duration": json.Number("36e2")}}))
		require.Equal(t, want, outer.Get().(map[string]any)["seconds"])
	}
}
