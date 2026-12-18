package request

import (
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestPipedDocumentBudget(t *testing.T) {
	t.Setenv(maxPipedInputEnv, "3")
	for _, value := range []string{"", "ab", "abc"} {
		data, err := readPipedDocument(t.Context(), strings.NewReader(value))
		require.NoError(t, err)
		require.Equal(t, value, string(data))
	}
	source := strings.NewReader("abcdefgh")
	_, err := readPipedDocument(t.Context(), source)
	require.ErrorIs(t, err, ErrPipedInputTooLarge)
	require.Equal(t, 4, source.Len())
	_, err = readRequestFile(t.Context(), "-", strings.NewReader("abcd"), 0)
	require.ErrorIs(t, err, ErrPipedInputTooLarge)
	t.Setenv(maxPipedInputEnv, "9223372036854775807")
	_, err = readPipedDocument(t.Context(), strings.NewReader("valid"))
	require.NoError(t, err)
	for _, setting := range []string{"0", "-1", "9223372036854775808", "invalid"} {
		t.Setenv(maxPipedInputEnv, setting)
		_, err = readPipedDocument(t.Context(), source)
		require.ErrorIs(t, err, ErrInvalidPipedInputBudget)
		require.Equal(t, 4, source.Len())
	}
}

func TestPipedDocumentCancellationLeavesBorrowedPipeOpen(t *testing.T) {
	t.Setenv(maxPipedInputEnv, "4194304")
	in, out, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { in.Close(); out.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := readPipedDocument(ctx, in)
		done <- err
	}()
	// Finishing this write requires the reader to drain the OS pipe.
	_, err = io.CopyN(out, strings.NewReader(strings.Repeat("a", 2<<20)), 2<<20)
	require.NoError(t, err)
	cancel()
	select {
	case err := <-done:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(5 * time.Second):
		t.Fatal("the reader waited for EOF after cancellation")
	}
	_, err = in.Stat()
	require.NoError(t, err)
}

func TestRequestFileWaitsForProducerAndEOF(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		var got map[string]any
		done := make(chan error, 1)
		go func() {
			var err error
			got, err = readRequestFile(t.Context(), "-", reader, 0)
			done <- err
		}()
		// Wait until the reader blocks, first on an idle pipe and then
		// after a complete object with the producer still connected.
		synctest.Wait()
		require.Empty(t, done)
		_, err := io.WriteString(writer, `{"store":false}`)
		require.NoError(t, err)
		synctest.Wait()
		require.Empty(t, done)
		require.NoError(t, writer.Close())
		require.NoError(t, <-done)
		require.Equal(t, map[string]any{"store": false}, got)
	})
}
