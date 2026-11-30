package request

import (
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Signal the read after the complete document, without relying on a producer delay.
type requestFileEOFReader struct {
	io.Reader
	readDocument bool
	waiting      chan struct{}
}

func (r *requestFileEOFReader) Read(p []byte) (int, error) {
	if r.readDocument {
		close(r.waiting)
		r.readDocument = false
	}
	n, err := r.Reader.Read(p)
	if n > 0 {
		r.readDocument = true
	}
	return n, err
}

func TestRequestFileWaitsForEOFAfterCompleteDocument(t *testing.T) {
	reader, writer := io.Pipe()
	t.Cleanup(func() { reader.Close() })
	t.Cleanup(func() { writer.Close() })
	input := &requestFileEOFReader{Reader: reader, waiting: make(chan struct{})}
	type result struct {
		object map[string]any
		err    error
	}
	done := make(chan result, 1)
	go func() {
		object, err := readRequestFile("-", input, 0)
		done <- result{object, err}
	}()

	_, err := io.WriteString(writer, `{"model":"synthetic","input":"hello"}`)
	require.NoError(t, err)
	select {
	case got := <-done:
		t.Fatalf("request input completed before EOF: %v", got.err)
	case <-input.waiting:
		// The complete object was consumed; the producer still owns an open pipe.
	case <-time.After(5 * time.Second):
		t.Fatal("request reader did not consume the document")
	}
	require.NoError(t, writer.Close())
	select {
	case got := <-done:
		require.NoError(t, got.err)
		require.Equal(t, map[string]any{"model": "synthetic", "input": "hello"}, got.object)
	case <-time.After(5 * time.Second):
		t.Fatal("request reader did not finish after EOF")
	}
}
