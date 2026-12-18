package requestflag

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStructuredOperandRejectsInvalidDocuments(t *testing.T) {
	for _, input := range []string{
		"- private\n---\n- second\n",
		"---\n---\n- private\n",
		"private\n---\n",
		"---\nprivate\n...\n---\nsecond\n",
		"key: private\xff",
	} {
		_, err := decodeStructuredOperand(input, reflect.TypeFor[any](), "input-structured")
		require.Error(t, err)
		require.NotContains(t, err.Error(), "private")
	}
}

func TestRequiredDocumentRejectsMalformedUTF8(t *testing.T) {
	flag := &Flag[map[string]any]{Name: "metadata", RequireDocument: true}
	err := flag.Set("metadata", "key: private\xff")
	require.Error(t, err)
	require.NotContains(t, err.Error(), "private")
	require.False(t, flag.IsSet())
}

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
	var value any
	require.ErrorIs(t, readSingleJSON(ctx, reader, &value), context.Canceled)
	require.Nil(t, value)
}

func TestPipedJSONCanceledAtEOF(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Cancel while checking for trailing input, after building the value.
	reader := io.MultiReader(
		strings.NewReader(`[null,{"a":1}]`),
		&cancelAfterFirstJSONRead{Reader: strings.NewReader(""), cancel: cancel},
	)
	var value any
	require.ErrorIs(t, readSingleJSON(ctx, reader, &value), context.Canceled)
	require.Nil(t, value)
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
