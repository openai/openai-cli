package output

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestBrokenPipeWindowsWriteErrors(t *testing.T) {
	for _, code := range []error{windows.ERROR_NO_DATA, windows.ERROR_BROKEN_PIPE} {
		err := &os.PathError{Op: "write", Path: "|1", Err: code}
		require.True(t, IsBrokenPipe(&WriteError{Err: err}))
		require.False(t, IsBrokenPipe(err))
		require.False(t, IsBrokenPipe(&WriteError{Err: errors.Join(err, windows.ERROR_ACCESS_DENIED)}))
	}
}
