package vectorstores

import (
	"context"
	"errors"
	"io"
	"os"
	"syscall"

	"github.com/openai/openai-cli/internal/apiform"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

func (s *sdkService) UploadFile(ctx context.Context, path string, expected os.FileInfo) (file *openai.FileObject, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	upload, err := openUpload(ctx, path, expected)
	if err != nil {
		return nil, err
	}
	var body io.Closer
	options, err := request.MultipartRequestOptions(map[string]any{
		"file": upload, "purpose": "assistants",
	}, apiform.FormatBrackets, func(closer io.Closer) { body = closer })
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, body.Close())
	}()
	// MultipartRequestOptions streams once and disables SDK upload retries.
	var attempt mutationAttempt
	options = append(options, option.WithMiddleware(attempt.observe))
	file, err = s.client.Files.New(ctx, openai.FileNewParams{}, options...)
	if file != nil && !validResponseID(file.JSON.ID) {
		file = nil
	}
	if err == nil && file == nil {
		err = workspaceFailure("The API returned no file ID.", nil)
	}
	return file, attempt.failure(err)
}

var errChangedSelection = workspaceFailure("File changed. Press Esc.\nSelect the file again.", nil)

func openUpload(ctx context.Context, path string, expected os.FileInfo) (request.FileUpload, error) {
	// Open before validation, without waiting for a FIFO writer after replacement.
	// Never reopen the path after checking the owned descriptor.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		message := "Could not open this file. Check its path and permissions."
		switch {
		case errors.Is(err, os.ErrNotExist):
			message = "File not found.\nCheck the path or browse for the file."
		case errors.Is(err, os.ErrPermission):
			message = "You don't have permission to read this file.\nChoose a file you can open."
		}
		return request.FileUpload{}, workspaceFailure(message, err)
	}
	info, err := file.Stat()
	if err != nil {
		return request.FileUpload{}, errors.Join(workspaceFailure("Could not read the selected file. Check its path and permissions.", err), file.Close())
	}
	if expected != nil && (!os.SameFile(expected, info) || expected.Size() != info.Size() || !expected.ModTime().Equal(info.ModTime())) {
		return request.FileUpload{}, errors.Join(errChangedSelection, file.Close())
	}
	if !info.Mode().IsRegular() {
		if info.IsDir() {
			return request.FileUpload{}, errors.Join(workspaceFailure("You selected a folder.\nChoose a file inside it.", nil), file.Close())
		}
		return request.FileUpload{}, errors.Join(workspaceFailure("Choose a regular file to upload.", nil), file.Close())
	}
	if err := ctx.Err(); err != nil {
		return request.FileUpload{}, errors.Join(err, file.Close())
	}
	upload, err := request.FileUploadFromFile(file)
	if err != nil {
		return request.FileUpload{}, workspaceFailure("Could not read the selected file. Check its path and permissions.", err)
	}
	return upload, nil
}
