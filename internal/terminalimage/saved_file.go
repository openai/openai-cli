package terminalimage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"

	_ "golang.org/x/image/webp"
)

// ErrSavedImageChanged means the preview bytes differ from the completed save.
var ErrSavedImageChanged = errors.New("saved image contents changed before preview")

// ReadSaved decodes an optional preview. These limits protect terminal rendering;
// they never limit the API response or change the original saved image.
func ReadSaved(ctx context.Context, path string) (image.Image, error) {
	preview, err := readSaved(ctx, path, nil)
	return preview.Image, err
}

// ReadSavedMatching previews only the response bytes recorded by a prior save.
// Both identity checks and decoding apply to the same bounded snapshot, so a
// replaced path or a rewritten open file cannot substitute another image.
func ReadSavedMatching(ctx context.Context, path string, expected [sha256.Size]byte) (image.Image, error) {
	preview, err := readSaved(ctx, path, &expected)
	return preview.Image, err
}

// DecodePreview decodes temporary image bytes using the same optional-preview
// limits as saved images. It never writes a file or limits the API response.
func DecodePreview(ctx context.Context, source io.Reader) (image.Image, error) {
	preview, err := decodePreview(ctx, source, nil)
	return preview.Image, err
}

// ReadSavedSnapshot returns the original encoded bytes and decoded format
// from the same bounded, verified preview. Callers need not reopen the path.
func ReadSavedSnapshot(ctx context.Context, path string, expected [sha256.Size]byte) ([]byte, string, error) {
	preview, err := readSaved(ctx, path, &expected)
	return preview.data, preview.format, err
}

type savedPreview struct {
	image.Image
	data   []byte
	format string
}

func readSaved(ctx context.Context, path string, expected *[sha256.Size]byte) (savedPreview, error) {
	if err := ctx.Err(); err != nil {
		return savedPreview{}, err
	}
	// A pathname can change from a regular image to a FIFO before it is opened.
	// Open without waiting for a writer, then check the descriptor we will read.
	file, err := openSavedImage(path)
	if err != nil {
		return savedPreview{}, err
	}
	defer file.Close()
	return readSavedFile(ctx, file, expected)
}

// readSavedFile validates and decodes one bounded snapshot. Its caller owns file.
func readSavedFile(ctx context.Context, file *os.File, expected *[sha256.Size]byte) (savedPreview, error) {
	if err := ctx.Err(); err != nil {
		return savedPreview{}, err
	}
	info, err := file.Stat()
	if err != nil {
		return savedPreview{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 64<<20 {
		return savedPreview{}, errors.New("image is not a regular file or exceeds the 64 MiB preview limit")
	}
	return decodePreview(ctx, file, expected)
}

func decodePreview(ctx context.Context, source io.Reader, expected *[sha256.Size]byte) (savedPreview, error) {
	if err := ctx.Err(); err != nil {
		return savedPreview{}, err
	}
	// Another process can rewrite even an already-open regular file. Inspect and
	// decode the same bytes so the dimension check applies to the decoded image.
	reader := io.LimitReader(source, (64<<20)+1)
	digest := sha256.New()
	if expected != nil {
		reader = io.TeeReader(reader, digest)
	}
	data, err := io.ReadAll(contextReader{ctx, reader})
	if err != nil {
		return savedPreview{}, err
	}
	if len(data) > 64<<20 {
		return savedPreview{}, errors.New("image exceeds the 64 MiB preview limit")
	}
	if expected != nil && !bytes.Equal(digest.Sum(nil), expected[:]) {
		return savedPreview{}, ErrSavedImageChanged
	}
	config, format, err := image.DecodeConfig(contextReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return savedPreview{}, err
	}
	if format != "png" && format != "jpeg" && format != "webp" {
		return savedPreview{}, image.ErrFormat
	}
	if config.Width < 1 || config.Height < 1 || int64(config.Width)*int64(config.Height) > 16<<20 {
		return savedPreview{}, errors.New("image exceeds the 16 megapixel preview limit")
	}
	result, _, err := image.Decode(contextReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return savedPreview{}, err
	}
	if err := ctx.Err(); err != nil {
		return savedPreview{}, err
	}
	return savedPreview{result, data, format}, nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	// io.ReadAll grows its read buffer. Bound each read so snapshot hashing and
	// image decoding recheck cancellation after at most 32 KiB of input.
	n, err := r.reader.Read(p[:min(len(p), 32<<10)])
	if canceled := r.ctx.Err(); canceled != nil {
		return n, errors.Join(err, canceled)
	}
	return n, err
}
