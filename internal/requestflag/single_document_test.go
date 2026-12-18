package requestflag

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPipedYAMLMatchesDirectDecoding(t *testing.T) {
	for _, document := range []string{
		"# comment\n",
		"---\n",
		"---\nnull\n...\n",
		"defaults: &values {model: fixture, count: 4}\ncopy: *values\n",
		"base: &data {first: old}\nmerged: {<<: *data, second: new}\n",
		"content: |\n  ---\n  next line\n",
		"%YAML 1.2\n---\nvalue: !!str 123\n",
	} {
		var expected, actual any
		require.NoError(t, UnmarshalYAMLOrJSON([]byte(document), &expected))
		require.NoError(t, UnmarshalSingleDocument(t.Context(), []byte(document), &actual))
		require.Equal(t, expected, actual)
	}
}

func TestPipedYAMLPreservesReplacementCharacter(t *testing.T) {
	var actual map[string]any
	require.NoError(t, UnmarshalSingleDocument(t.Context(), []byte("\ufeffinput: 世界\ufffd\n"), &actual))
	require.Equal(t, "世界\ufffd", actual["input"])
}

func TestPipedJSONStopsValidationOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := &cancelAfterFirstJSONRead{Reader: strings.NewReader(`[1,2,3]`), cancel: cancel}
	require.ErrorIs(t, checkJSONKeys(ctx, json.NewDecoder(reader)), context.Canceled)
}

type cancelAfterFirstJSONRead struct {
	*strings.Reader
	cancel context.CancelFunc
}

func (r *cancelAfterFirstJSONRead) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	r.cancel()
	return n, err
}
