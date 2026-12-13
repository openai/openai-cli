package output

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
)

// SaveNewFile writes a private file in the requested directory and publishes it
// only after write succeeds. Unlike a download to an existing file, this must
// never open, truncate, or replace an existing destination.
func SaveNewFile(ctx context.Context, path string, write func(io.Writer) error) (err error) {
	directory, name := filepath.Split(path)
	if directory == "" {
		directory = "."
	}
	if name == "" {
		return NewDownloadSaveError("Choose a new file with --output PATH.", os.ErrInvalid)
	}
	if _, err := os.Lstat(path); err == nil {
		return NewDownloadSaveError("The destination already exists. Choose a new --output path.", os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return NewDownloadSaveError("Check the output filename and directory permissions.", err)
	}
	stage, err := newDownloadStage(directory)
	if err != nil {
		return NewDownloadSaveError("Could not create a temporary file. Check the output directory and permissions.", err)
	}
	var saved os.FileInfo
	cleanup := sync.OnceValue(stage.cleanup)
	defer func() {
		if finishErr := finishDownloadStage(cleanup, path, saved); finishErr != nil {
			err = NewDownloadSaveError("Could not verify the output or clean up its temporary file. Check the output directory.", errors.Join(err, finishErr))
		}
	}()

	// A blocked request or diagnostic must not hold the temporary file after
	// cancellation. Join cleanup before inspecting the stage or publishing it.
	file := stage.file
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(done)
		_ = cleanup()
	})
	digest := sha256.New()
	if err = DownloadContextError(ctx); err == nil {
		err = write(io.MultiWriter(file, digest))
	}
	if !stop() {
		<-done
	}
	if err = errors.Join(err, DownloadContextError(ctx)); err != nil {
		return err
	}
	err = errors.Join(file.Sync(), verifyNewFile(ctx, file, digest.Sum(nil)),
		stage.closeWriter(), stage.verify(), DownloadContextError(ctx))
	if err != nil {
		return unpublishedFileError(err)
	}
	parent, parentErr := os.Stat(directory)
	pinned, pinnedErr := stage.root.Stat(".")
	if parentErr != nil || pinnedErr != nil || !os.SameFile(parent, pinned) {
		return NewDownloadSaveError("The output directory changed. Check the destination before retrying.",
			errors.Join(ErrDownloadDestinationChanged, parentErr, pinnedErr))
	}
	var incomplete bool
	saved, incomplete, err = publishNewDownload(ctx, stage, name, stage.root.Link)
	if err != nil {
		switch {
		case saved != nil || incomplete:
			return NewDownloadSaveError("Could not finish saving. Check the destination for a complete or partial file.", err)
		case errors.Is(err, os.ErrExist):
			return NewDownloadSaveError("The destination already exists. Choose a new --output path.", err)
		default:
			return unpublishedFileError(err)
		}
	}
	return nil
}

// Leave cancellation to the caller's interruption handler. A cancellation
// during verification or an exclusive copy is not evidence of a disk error.
func unpublishedFileError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, ErrDownloadDestinationChanged) {
		return NewDownloadSaveError("The temporary file changed. Check the output directory before retrying.", err)
	}
	return NewDownloadSaveError("Could not save the file. Check the output directory and available space.", err)
}

// Identity checks alone cannot detect a same-inode edit between pages.
// Read at most the bytes written through our descriptor, even during append.
func verifyNewFile(ctx context.Context, file *os.File, expected []byte) error {
	size, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	actual := sha256.New()
	if err := CopyDownloadData(ctx, actual, io.NewSectionReader(file, 0, size)); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() != size || !bytes.Equal(actual.Sum(nil), expected) {
		return ErrDownloadDestinationChanged
	}
	return nil
}
