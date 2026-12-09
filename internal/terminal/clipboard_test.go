package terminal

import (
	"context"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestRemoteClipboardWriterUsesOnlyEncodedClipboardBytes(t *testing.T) {
	t.Setenv("SSH_TTY", "/dev/synthetic-terminal")
	var writes []string
	write := ClipboardWriter(func(s string) { writes = append(writes, s) })
	raw := "printf %s \\\n  '世界' | openai audio speak --output speech.wav"
	confirmed, err := write(t.Context(), raw)
	require.NoError(t, err)
	require.False(t, confirmed)
	require.Equal(t, []string{ansi.SetSystemClipboard(raw)}, writes)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = write(ctx, raw)
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, writes, 1)
}
