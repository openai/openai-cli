package output

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBrokenPipeDoesNotHideFailureOrCancellation(t *testing.T) {
	pipe := &WriteError{Err: syscall.EPIPE}
	require.True(t, IsBrokenPipe(pipe))
	require.True(t, IsBrokenPipe(fmt.Errorf("wrapped: %w", pipe)))
	require.True(t, IsBrokenPipe(errors.Join(pipe, pipe)))
	diagnostic := &DiagnosticError{Err: pipe}
	require.ErrorIs(t, diagnostic, pipe)
	require.False(t, IsBrokenPipe(diagnostic))
	for _, cause := range []error{
		context.Canceled, context.DeadlineExceeded, errors.New("the streamed response failed"),
		errors.New("upstream broken pipe"), diagnostic, syscall.EPIPE, io.ErrClosedPipe,
	} {
		require.False(t, IsBrokenPipe(errors.Join(pipe, cause)))
		require.False(t, IsBrokenPipe(fmt.Errorf("wrapped: %w", errors.Join(pipe, cause))))
	}
}

func TestBrokenPipeClosedReader(t *testing.T) {
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer w.Close()
	require.NoError(t, r.Close())

	_, err = (Writer{Context: t.Context(), Sink: w}).Write([]byte("record"))
	require.Error(t, err)
	require.True(t, IsBrokenPipe(err), "closed OS pipe: %v", err)
	require.False(t, IsBrokenPipe(errors.Unwrap(err)), "unmarked pipe errors must propagate")
}

func TestBrokenPipeSinkCauses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cause    error
		graceful bool
	}{
		{"closed reader", nil, true},
		{"only pipes", errors.Join(syscall.EPIPE, fmt.Errorf("wrapped: %w", io.ErrClosedPipe)), true},
		{"canceled", errors.Join(syscall.EPIPE, context.Canceled), false},
		{"deadline", fmt.Errorf("write: %w, %w", io.ErrClosedPipe, context.DeadlineExceeded), false},
		{"diagnostic", errors.Join(syscall.EPIPE, &DiagnosticError{Err: syscall.EPIPE}), false},
		{"nested failure", fmt.Errorf("flush: %w", errors.Join(io.ErrShortWrite, syscall.EPIPE)), false},
		{"closed file", os.ErrClosed, false},
		{"misleading path", &os.PathError{Op: "write", Path: "broken pipe", Err: syscall.ENOSPC}, false},
		{"message only", errors.New("write: broken pipe"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w := io.Pipe()
			defer w.Close()
			require.NoError(t, r.CloseWithError(tc.cause))
			_, err := (Writer{Context: t.Context(), Sink: w}).WriteString("record")
			require.Error(t, err)
			require.Equal(t, tc.graceful, IsBrokenPipe(err))
		})
	}
}
