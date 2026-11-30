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
