//go:build windows

package updatenotice

import (
	"errors"
	"testing"
)

func TestDisableUpdatesLookupFailure(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	if err := SetAutomaticUpdates(t.Context(), "1.0.0", false); err == nil || errors.Is(err, ErrUnmanagedInstallation) {
		t.Fatalf("lookup failure reported as successful disable or unmanaged installation: %v", err)
	}
}

func TestUnmanagedExecutablePath(t *testing.T) {
	// The test executable is outside the per-user managed installation.
	for _, worker := range []bool{false, true} {
		if _, err := managedExecutablePath(worker); !errors.Is(err, ErrUnmanagedInstallation) {
			t.Fatalf("unmanaged executable (worker=%v): %v", worker, err)
		}
	}
}
