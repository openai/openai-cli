package app

import (
	"io"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestStoredCompletionPageValidation(t *testing.T) {
	for name, page := range map[string]string{
		"not JSON":             `{"data":[`,
		"trailing junk":        `{"data":[],"has_more":false}{}`,
		"invalid encoding":     `{"data":[{"id":"` + "\xff" + `"}],"has_more":false}`,
		"missing records":      `{"has_more":false}`,
		"null records":         `{"data":null,"has_more":false}`,
		"missing has_more":     `{"data":[]}`,
		"string has_more":      `{"data":[],"has_more":"false"}`,
		"conflicting pages":    `{"data":[],"data":[{"id":"x"}],"has_more":false}`,
		"conflicting flags":    `{"data":[],"has_more":false,"has_more":true}`,
		"empty next page":      `{"data":[],"has_more":true}`,
		"wrong cursor":         `{"data":[{"id":"x"}],"last_id":"y","has_more":true}`,
		"wrong envelope":       `{"object":"error","data":[],"has_more":false}`,
		"embedded error":       `{"error":{"message":"private"},"data":[],"has_more":false}`,
		"invalid row":          `{"data":[{"id":"x"},null],"has_more":false}`,
		"no identifier":        `{"data":[{}],"has_more":false}`,
		"blank identifier":     `{"data":[{"id":" "}],"has_more":false}`,
		"numeric identifier":   `{"data":[{"id":1}],"has_more":false}`,
		"duplicate identifier": `{"data":[{"id":"a","id":"b"}],"has_more":true}`,
	} {
		t.Run(name, func(t *testing.T) {
			items, _, err := parseStoredCompletionPage(t.Context(), []byte(page))
			require.Error(t, err)
			require.Empty(t, items)
			require.NotContains(t, err.Error(), "private")
		})
	}

	items, more, err := parseStoredCompletionPage(t.Context(), []byte(`{"object":"list","data":[],"has_more":false,"last_id":null}`))
	require.NoError(t, err)
	require.False(t, more)
	require.Empty(t, items)
}

type exportWriterFunc func([]byte) (int, error)

func (f exportWriterFunc) Write(p []byte) (int, error) { return f(p) }

func TestStoredCompletionWriteFailureCountsCompleteLines(t *testing.T) {
	for _, tc := range []struct {
		name      string
		write     exportWriterFunc
		wantCount int64
		wantErr   error
	}{
		{"short write", func(p []byte) (int, error) { return len(p) - 1, nil }, 0, io.ErrShortWrite},
		{"partial failure", func(p []byte) (int, error) { return 1, io.ErrClosedPipe }, 0, io.ErrClosedPipe},
		{"error after line", func(p []byte) (int, error) { return len(p), io.ErrClosedPipe }, 1, io.ErrClosedPipe},
	} {
		t.Run(tc.name, func(t *testing.T) {
			records := &storedCompletionRecords{
				ctx: t.Context(), done: true,
				items: gjson.Parse(`[{"id":"x"},{"id":"y"}]`).Array(),
			}
			count, err := writeStoredCompletions(records, storedCompletionFilters{}, tc.write)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantCount, count)
			require.Len(t, records.items, 1)
		})
	}
}
