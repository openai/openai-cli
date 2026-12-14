package images

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type attachmentWriteFunc func([]byte) (int, error)

func (write attachmentWriteFunc) Write(p []byte) (int, error) { return write(p) }

func TestImageAttachmentCopyDuringRead(t *testing.T) {
	data := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte("x"), 128<<10)...)
	for _, mode := range []string{"truncate", "rewrite", "grow", "cancel", "write failure"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input.png")
			require.NoError(t, os.WriteFile(path, data, 0600))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			written := 0
			write := attachmentWriteFunc(func(p []byte) (int, error) {
				if written == 0 {
					switch mode {
					case "truncate":
						require.NoError(t, os.Truncate(path, 0))
					case "rewrite":
						require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte("y"), len(data)), 0600))
						// Also exercise filesystems with coarse timestamps.
						stamp := time.Unix(1000000000, 0)
						require.NoError(t, os.Chtimes(path, stamp, stamp))
					case "grow":
						require.NoError(t, os.Truncate(path, int64(len(data)+1)))
					case "cancel":
						cancel()
					case "write failure":
						return 0, io.ErrClosedPipe
					}
				}
				written += len(p)
				return len(p), nil
			})
			err := CopyAttachmentImage(ctx, write, path, "image/png")
			switch mode {
			case "cancel":
				require.ErrorIs(t, err, context.Canceled)
			case "write failure":
				require.ErrorIs(t, err, io.ErrClosedPipe)
			default:
				require.ErrorContains(t, err, "changed while reading")
			}
			require.LessOrEqual(t, written, len(data))
		})
	}
}
