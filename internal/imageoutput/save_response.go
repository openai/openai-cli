// Package imageoutput saves base64 Images API responses to local image files.
package imageoutput

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/privatefile"
)

// Decode items independently, without retaining another raw copy of large
// base64 payloads, so malformed siblings do not prevent saving valid images.
type responseImageItem struct {
	RevisedPrompt string
	Base64        string
	err           error
}

func (item *responseImageItem) UnmarshalJSON(raw []byte) error {
	var decoded struct {
		Base64        string          `json:"b64_json"`
		RevisedPrompt json.RawMessage `json:"revised_prompt"`
	}
	item.err = json.Unmarshal(raw, &decoded)
	item.Base64 = decoded.Base64
	_ = json.Unmarshal(decoded.RevisedPrompt, &item.RevisedPrompt)
	return nil
}

// JSON errors may include response scalar values. Retain the cause for callers
// without allowing sensitive image response data into the diagnostic string.
type responseJSONError struct{ cause error }

func (e responseJSONError) Error() string { return "invalid image response JSON" }
func (e responseJSONError) Unwrap() error { return e.cause }

// SavedImage identifies the bytes successfully written by the save operation.
// SHA256 lets an optional preview verify a reopened file before decoding it.
type SavedImage struct {
	Path          string
	SHA256        [sha256.Size]byte
	RevisedPrompt string
}

// SaveResponse saves every base64 image, returning completed files in
// response order even if siblings fail. Only incomplete files are removed.
// Cancellation stops the batch. URL responses are not downloaded. An omitted
// name uses local date/time; collisions receive -2, -3, and subsequent suffixes.
func SaveResponse(ctx context.Context, raw []byte, directory string, name ...string) (saved []SavedImage, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stem := "image-" + time.Now().Format("2006-01-02-150405")
	if len(name) > 1 {
		return nil, errors.New("provide only one image name")
	}
	if len(name) == 1 && name[0] != "" {
		normalized, err := NormalizeName(name[0])
		if err != nil {
			return nil, err
		}
		stem = normalized
	}
	var response struct {
		Data []responseImageItem `json:"data"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return nil, fmt.Errorf("parse image response: %w", responseJSONError{err})
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(response.Data) == 0 {
		return nil, errors.New("image response contains no images")
	}
	defer func() {
		if err != nil {
			err = fmt.Errorf("saved %d of %d images; could not finish saving: %w", len(saved), len(response.Data), err)
		}
	}()
	directory, err = ResolveDirectory(directory)
	if err != nil {
		return nil, err
	}
	var failures []error
	for i, item := range response.Data {
		if err := ctx.Err(); err != nil {
			return saved, errors.Join(append(failures, err)...)
		}
		if item.err != nil {
			failures = append(failures, fmt.Errorf("read image %d: %w", i+1, responseJSONError{item.err}))
			continue
		}
		if item.Base64 == "" {
			failures = append(failures, fmt.Errorf("image %d has no base64 image data; URL responses cannot be saved", i+1))
			continue
		}
		file, saveErr := saveImage(ctx, item.Base64, directory, stem)
		if saveErr != nil {
			failures = append(failures, fmt.Errorf("save image %d: %w", i+1, saveErr))
			if errors.Is(saveErr, context.Canceled) || errors.Is(saveErr, context.DeadlineExceeded) {
				return saved, errors.Join(failures...)
			}
			continue
		}
		file.RevisedPrompt = item.RevisedPrompt
		saved = append(saved, file)
	}
	return saved, errors.Join(failures...)
}

func saveImage(ctx context.Context, encoded, directory, stem string) (saved SavedImage, err error) {
	reader := contextReader{ctx, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(encoded))}
	var header [16]byte
	n, readErr := io.ReadFull(reader, header[:])
	if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		return saved, fmt.Errorf("decode base64 image: %w", readErr)
	}
	extension := imageExtension(header[:n])
	if extension == "" {
		// An SVG can start with an XML declaration or comments before its root.
		// Probe a separate decoder so every original byte is saved and hashed.
		probe := contextReader{ctx, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(encoded))}
		if hasSVGRoot(probe) {
			extension = ".svg"
		}
		if err := ctx.Err(); err != nil {
			return saved, err
		}
	}
	if extension == "" {
		return saved, errors.New("unsupported image data; expected PNG, JPEG, WebP, GIF, or SVG")
	}
	file, err := createImageFile(ctx, directory, stem, extension)
	if err != nil {
		return saved, err
	}
	defer func() {
		info, statErr := file.Stat()
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, imagePathError("close image file", file.Name(), closeErr))
		}
		if err != nil {
			if statErr != nil {
				err = errors.Join(err, imagePathError("inspect incomplete image file", file.Name(), statErr))
			} else if removeErr := removeOwnedFile(file.Name(), info); removeErr != nil {
				err = errors.Join(err, imagePathError("remove incomplete image file", file.Name(), removeErr))
			}
			saved = SavedImage{}
		}
	}()
	// Hash the response bytes as they are written, without reopening the path or
	// retaining another copy. A replacement or in-place rewrite cannot change
	// the expected content used by a later optional preview.
	digest := sha256.New()
	writer := io.MultiWriter(file, digest)
	if _, err := writer.Write(header[:n]); err != nil {
		return saved, imagePathError("write image file", file.Name(), err)
	}
	if _, err := io.Copy(writer, reader); err != nil {
		return saved, imagePathError("decode or write image file", file.Name(), err)
	}
	saved.Path = file.Name()
	copy(saved.SHA256[:], digest.Sum(nil))
	return saved, ctx.Err()
}

func createImageFile(ctx context.Context, directory, stem, extension string) (*os.File, error) {
	for sequence := int64(1); ; sequence++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		name := stem
		if sequence > 1 {
			name = fmt.Sprintf("%s-%d", stem, sequence)
		}
		// Exclusive creation handles concurrent saves atomically and never
		// follows an existing symlink or overwrites a user's file.
		path := filepath.Join(directory, name+extension)
		file, err := privatefile.CreatePath(path)
		if imageNameOccupied(path, err) {
			if sequence == maxImageSequence {
				return nil, errors.New("no unused image filename remains")
			}
			continue
		}
		if err != nil {
			return nil, imagePathError("create image file", path, err)
		}
		return file, nil
	}
}

// Container signatures choose extensions without decoding pixels or trusting a
// requested output format. This does not validate the entire image file.
func imageExtension(header []byte) string {
	switch {
	case bytes.HasPrefix(header, []byte("\x89PNG\r\n\x1a\n")):
		return ".png"
	case bytes.HasPrefix(header, []byte{0xff, 0xd8, 0xff}):
		return ".jpeg"
	case bytes.HasPrefix(header, []byte("GIF87a")), bytes.HasPrefix(header, []byte("GIF89a")):
		return ".gif"
	case len(header) >= 16 && string(header[:4]) == "RIFF" && string(header[8:12]) == "WEBP":
		switch string(header[12:16]) {
		case "VP8 ", "VP8L", "VP8X":
			return ".webp"
		}
	}
	return ""
}

// Read through the root element to identify SVG, leaving the rest of the document unparsed.
func hasSVGRoot(r io.Reader) bool {
	decoder := xml.NewDecoder(r)
	for {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch t := token.(type) {
		case xml.StartElement:
			return t.Name.Local == "svg" && (t.Name.Space == "" || t.Name.Space == "http://www.w3.org/2000/svg")
		case xml.CharData:
			if len(bytes.TrimSpace(bytes.TrimPrefix(t, []byte("\uFEFF")))) != 0 {
				return false
			}
		}
	}
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
