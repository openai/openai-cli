package requestflag

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestYAMLTaggedStrings(t *testing.T) {
	for _, scalar := range []string{"00123", "18446744073709551616", "0x10", "0b0101", "1_000", "-000", "1.230", "1e+3", "TRUE", "False", "null", "~", ".Inf", ".nan"} {
		t.Run(scalar, func(t *testing.T) {
			data := []byte("key: !!str " + scalar + "\n")
			expected := map[string]any{"key": scalar}
			var direct, piped any
			require.NoError(t, UnmarshalYAMLOrJSON(data, &direct))
			require.Equal(t, expected, direct)
			require.NoError(t, UnmarshalSingleDocument(t.Context(), data, &piped))
			require.Equal(t, expected, piped)
			explicit, err := UnmarshalRequestObject(data)
			require.NoError(t, err)
			require.Equal(t, expected, explicit)
		})
	}
}

func TestYAMLTaggedStringsPreserveAliasesAndOtherTypes(t *testing.T) {
	const document = `first: &a !!str 00123
copy: *a
second: !!str &b null
also: *b
quoted: !!str "x\ny"
!!str 00077: !!str 00021
text: |
  !!str 00123
nested: [!!str TRUE, true, null, 123]
comment: !!str # comment
  0x10
missing: !!str
`
	got, err := UnmarshalRequestObject([]byte(document))
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"first": "00123", "copy": "00123", "second": "null", "also": "null", "quoted": "x\ny",
		"00077": "00021", "text": "!!str 00123\n", "nested": []any{"TRUE", true, nil, uint64(123)}, "comment": "0x10", "missing": "",
	}, got)
}
