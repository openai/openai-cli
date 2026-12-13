package images

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/input"
)

// CopyAttachmentImage copies a verified local image. Discard the destination on
// failure, including when the file changes while the caller encodes it.
func CopyAttachmentImage(ctx context.Context, dst io.Writer, path, mediaType string) error {
	return copyAttachment(ctx, dst, path, func(kind string) bool { return kind == mediaType })
}

// AttachmentURL keeps the inspected bytes for both terminal preview and submission.
// An empty expected type allows a new attachment of any supported image type.
func AttachmentURL(ctx context.Context, path, expected string) (string, error) {
	var data strings.Builder
	encoder := base64.NewEncoder(base64.StdEncoding, &data)
	err := copyAttachment(ctx, encoder, path, func(kind string) bool {
		data.WriteString("data:" + kind + ";base64,")
		return expected == "" || expected == kind
	})
	if err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}
	return data.String(), ctx.Err()
}

func copyAttachment(ctx context.Context, dst io.Writer, path string, accept func(string) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	before, err := os.Stat(path)
	if err != nil {
		return err
	}
	file, kind, err := openAttachmentImage(path)
	if err != nil {
		return err
	}
	defer file.Close()
	if !accept(kind) {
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
