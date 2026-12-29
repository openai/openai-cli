//go:build !darwin && !windows

package updatenotice

import (
	"context"
	"os"
)

// These platforms do not attach download security metadata.
func preservePreparedImageTrust(*os.File, *os.File) error { return nil }

func pinActivationImage(_ context.Context, _ *os.Root, file *os.File, before os.FileInfo, _ string) (*os.File, os.FileInfo, error) {
	return file, before, nil
}
