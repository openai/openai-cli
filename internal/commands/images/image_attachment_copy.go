package images

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/openai/openai-cli/internal/input"
)

// CopyAttachmentImage copies a verified local image. Discard the destination on
// failure, including when the file changes while the caller encodes it.
func CopyAttachmentImage(ctx context.Context, dst io.Writer, path, mediaType string) error {
	before, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, kind, err := openAttachmentImage(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if kind != mediaType {
		return errors.New("image type does not match the export")
	}
	// Stop at the original length even if a writer keeps appending.
	src := io.LimitReader(input.NewBorrowedFileReader(ctx, file), before.Size())
	n, err := io.Copy(dst, src)
	if err != nil {
		return err
	}
	after, err := file.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || n != before.Size() || after.Size() != n || !after.ModTime().Equal(before.ModTime()) {
		return errors.New("image changed while reading")
	}
	return ctx.Err()
}
