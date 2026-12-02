package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"syscall"

	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/terminalimage"
)

// A saved pathname may now point at a different file or FIFO. Validate the
// descriptor we read and hash the same bytes that we send to the export stage.
func copyHistoryResult(ctx context.Context, dst io.Writer, f imageHistoryFile) (err error) {
	file, err := os.OpenFile(f.Path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return terminalimage.ErrSavedImageChanged
	}
	hash := sha256.New()
	if err := clioutput.CopyDownloadData(ctx, io.MultiWriter(dst, hash), file); err != nil {
		return err
	}
	if hex.EncodeToString(hash.Sum(nil)) != f.SHA256 {
		return terminalimage.ErrSavedImageChanged
	}
	return ctx.Err()
}
func exportHistoryResult(ctx context.Context, out io.Writer, file imageHistoryFile) (err error) {
	stage, cleanup, err := clioutput.NewTemporaryDownload()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, cleanup()) }()
	if err := copyHistoryResult(ctx, stage, file); err != nil {
		return err
	}
	if _, err := stage.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return clioutput.CopyBinaryOutput(ctx, out, stage)
}
