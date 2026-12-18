package request

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
)

func TestNamedRequestFileUsesCheckedDescriptor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "request.json")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := readRequestFile(ctx, path, nil, 0)
	require.ErrorIs(t, err, context.Canceled)
	_, err = readRequestFile(t.Context(), path, nil, 0)
	require.EqualError(t, err, "cannot read --request-file input")
	_, err = readRequestFile(t.Context(), filepath.Dir(path), nil, 1)
	require.EqualError(t, err, "use a regular --request-file when a request parameter reads stdin")
	require.NoError(t, os.WriteFile(path, []byte(`{"input":"test"}`), 0600))
	t.Setenv(maxPipedInputEnv, "1")
	got, err := readRequestFile(t.Context(), path, nil, 1)
	require.NoError(t, err)
	require.Equal(t, map[string]any{"input": "test"}, got)
}

func TestNamedDocumentReadsToEOF(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 4096)
	for _, hint := range []int64{-1, 0, 1, 512, 4096, 8192, math.MaxInt64} {
		got, err := readNamedDocument(t.Context(), iotest.HalfReader(bytes.NewReader(data)), hint)
		require.NoError(t, err)
		require.Equal(t, data, got)
		src := io.MultiReader(bytes.NewReader(data), iotest.ErrReader(io.ErrUnexpectedEOF))
		_, err = readNamedDocument(t.Context(), src, hint)
		require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	}
}

type cancelNamedRead struct {
	io.Reader
	cancel context.CancelFunc
}

func (r cancelNamedRead) Read(p []byte) (int, error) {
	r.cancel()
	return r.Reader.Read(p)
}

func TestNamedDocumentCancellationBetweenReads(t *testing.T) {
	for _, hint := range []int64{0, 1024} {
		ctx, cancel := context.WithCancel(t.Context())
		src := cancelNamedRead{bytes.NewReader([]byte("partial")), cancel}
		_, err := readNamedDocument(ctx, src, hint)
		cancel()
		require.ErrorIs(t, err, context.Canceled)
	}
}

func BenchmarkNamedRequestFile(b *testing.B) {
	for _, sizeMiB := range []int{1, 8, 32} {
		b.Run(fmt.Sprintf("%dMiB", sizeMiB), func(b *testing.B) {
			path := filepath.Join(b.TempDir(), "request.json")
			data := append([]byte(`{"input":"`), bytes.Repeat([]byte("x"), sizeMiB<<20)...)
			data = append(data, `","store":false}`...)
			require.NoError(b, os.WriteFile(path, data, 0600))
			b.SetBytes(int64(len(data)))
			b.ReportAllocs()
			for b.Loop() {
				got, err := readRequestFile(b.Context(), path, nil, 0)
				if err != nil || got["store"] != false {
					b.Fatalf("unexpected request, error %v", err)
				}
			}
		})
	}
}

func TestNamedDocumentSizeMayChangeAfterOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "document")
	for _, size := range []int{128, 4096} {
		require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("a"), 1024), 0600))
		file, hint, err := openRequestFile(path, true)
		require.NoError(t, err)
		require.EqualValues(t, 1024, hint)
		want := bytes.Repeat([]byte("b"), size)
		require.NoError(t, os.WriteFile(path, want, 0600))
		got, err := readNamedDocument(t.Context(), file, hint)
		require.NoError(t, file.Close())
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func TestNamedDeviceHasNoSizeHint(t *testing.T) {
	file, hint, err := openRequestFile(os.DevNull, false)
	require.NoError(t, err)
	defer file.Close()
	require.Zero(t, hint)
	got, err := readNamedDocument(t.Context(), file, hint)
	require.NoError(t, err)
	require.Empty(t, got)
}
