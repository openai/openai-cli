package request

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

const requestFileCapability = "openai-request-file"

// EnableRequestFile opts a reviewed command into explicit whole-request input.
func EnableRequestFile(command *cli.Command) {
	if command.Metadata == nil {
		command.Metadata = make(map[string]any)
	}
	flag := &cli.StringFlag{
		Name:      "request-file",
		Usage:     "Read a JSON or YAML request from a file. Use - to wait for the pipe to close.",
		OnlyOnce:  true,
		TakesFile: true,
	}
	command.Metadata[requestFileCapability] = flag
	command.Flags = append(command.Flags, flag)
}

// RequestFileFlag returns the registered whole-request input flag, if supported.
func RequestFileFlag(command *cli.Command) *cli.StringFlag {
	flag, _ := command.Metadata[requestFileCapability].(*cli.StringFlag)
	return flag
}

func readRequestFile(ctx context.Context, path string, stdin io.Reader, explicitStdin int) (map[string]any, error) {
	var data []byte
	var err error
	if IsStdinPath(path) {
		if explicitStdin != 0 {
			return nil, errors.New("--request-file - and a request parameter both use stdin")
		}
		data, err = readPipedDocument(ctx, stdin)
		if err != nil {
			if errors.Is(err, ErrInvalidPipedInputBudget) || errors.Is(err, ErrPipedInputTooLarge) || ctx.Err() != nil {
				return nil, err
			}
			return nil, errors.New("cannot read --request-file input")
		}
	} else {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file, size, err := openRequestFile(path, explicitStdin != 0)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		data, err = readNamedDocument(ctx, file, size)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return nil, errors.New("cannot read --request-file input")
		}
	}
	return requestflag.UnmarshalRequestObjectContext(ctx, data)
}

// Size is only an allocation hint. Keep incremental reads for streams,
// small files and very large or unrepresentative sizes. Always read to EOF
// so a stale stat cannot truncate the request or zero-pad a shortened file.
func readNamedDocument(ctx context.Context, src io.Reader, size int64) ([]byte, error) {
	const maxInitialBuffer = 64 << 20
	reader := pipedDocumentReader{ctx, src}
	if size < bytes.MinRead || size > maxInitialBuffer {
		return io.ReadAll(reader)
	}
	var buf bytes.Buffer
	// ReadFrom needs MinRead spare capacity for its final EOF probe.
	buf.Grow(int(size) + bytes.MinRead)
	_, err := buf.ReadFrom(reader)
	return buf.Bytes(), err
}

func openRequestFile(path string, fieldUsesStdin bool) (*os.File, int64, error) {
	cannotRead := errors.New("cannot read --request-file input")
	var expected os.FileInfo
	if fieldUsesStdin {
		// A device path can duplicate stdin, even when stdin points to a regular file.
		info, err := os.Stat(path)
		if err != nil {
			return nil, 0, cannotRead
		}
		if !info.Mode().IsRegular() {
			return nil, 0, errors.New("use a regular --request-file when a request parameter reads stdin")
		}
		expected = info
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, cannotRead
	}
	// Use the same descriptor to check the file and obtain an allocation hint.
	opened, err := file.Stat()
	if expected != nil && (err != nil || !os.SameFile(expected, opened)) {
		file.Close()
		return nil, 0, cannotRead
	}
	if err == nil && opened.Mode().IsRegular() {
		return file, opened.Size(), nil
	}
	return file, 0, nil
}
