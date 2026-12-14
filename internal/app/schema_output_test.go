package app

import (
	"context"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openai/openai-cli/internal/terminal"
	"github.com/stretchr/testify/require"
)

func TestSchemaWriterSharesDetachedStartupContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deadline := time.Now().Add(time.Minute)
		parent, cancel := context.WithDeadline(t.Context(), deadline)
		defer cancel()

		// Only compare the worker's identity. Its zero value cannot write or close.
		inert := &terminal.Output{}
		var startup context.Context
		writer, err := newSchemaWriter(parent, "", nil, func(ctx context.Context, _ string, _ *os.File) (*terminal.Output, error) {
			require.Nil(t, startup, "unexpected second startup")
			startup = ctx
			return inert, nil
		})
		require.NoError(t, err)
		require.Same(t, inert, writer.worker)
		require.NotSame(t, parent, startup)
		require.Equal(t, terminal.DetachedOutputContext(parent), startup)
		require.Same(t, startup, writer.ctx, "replacement writes must retain the marked startup context")

		got, ok := writer.ctx.Deadline()
		require.True(t, ok)
		require.Equal(t, deadline, got)
		require.NoError(t, writer.ctx.Err())
		cancel()
		require.ErrorIs(t, startup.Err(), context.Canceled)
		require.ErrorIs(t, writer.ctx.Err(), context.Canceled)
	})
}

func TestSchemaExplorerCancellationAllowsInputShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		viewer, cancel := context.WithCancel(t.Context())
		writes, stop := schemaExplorerOutputContext(viewer)
		defer stop()
		cancel()
		synctest.Wait()
		require.ErrorIs(t, viewer.Err(), context.Canceled)

		// A pending input event can consume the full reader timeout.
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		require.NoError(t, writes.Err(), "renderer still needs to restore the terminal")

		// A blocked reset cannot extend the shutdown budget indefinitely.
		time.Sleep(500 * time.Millisecond)
		synctest.Wait()
		require.ErrorIs(t, writes.Err(), context.Canceled)
	})
}
