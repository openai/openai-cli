package images

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/muesli/cancelreader"
	"github.com/stretchr/testify/require"
)

func TestInteractiveImageReaderCancellation(t *testing.T) {
	input, writer, err := os.Pipe()
	require.NoError(t, err)
	defer input.Close()
	defer writer.Close()
	source, err := newInteractiveImageReader(input)
	require.NoError(t, err)

	done := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := source.Read(b[:])
		done <- err
	}()
	// The context callback, key handler and viewer cleanup can all cancel.
	var callers sync.WaitGroup
	for range 3 {
		callers.Go(func() { source.Cancel() })
	}
	callers.Wait()
	select {
	case err := <-done:
		require.ErrorIs(t, err, cancelreader.ErrCanceled)
	case <-time.After(2 * time.Second):
		t.Fatal("idle read survived cancellation")
	}

	// Both descriptors are readable. Cancellation must win without taking
	// the next keystroke from the caller.
	_, err = writer.Write([]byte{'x'})
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	var data [1]byte
	n, err := source.Read(data[:])
	require.Zero(t, n)
	require.ErrorIs(t, err, cancelreader.ErrCanceled)
	require.NoError(t, source.Close())
	n, err = input.Read(data[:])
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, byte('x'), data[0])
}
