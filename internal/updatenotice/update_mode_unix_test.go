//go:build darwin || linux

package updatenotice

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDisableUpdatesLookupFailure(t *testing.T) {
	if os.Getenv("OPENAI_CLI_TEST_UPDATE_LOOKUP") == "1" {
		path, err := managedExecutablePath(false)
		if err != nil {
			t.Fatal(err)
		}
		installation, err := openInstallation(path)
		if err != nil {
			t.Fatal(err)
		}
		defer installation.close()
		changeTestUpdateMode(t, installation, "", automaticUpdates)
		home := os.Getenv("HOME")
		for _, brokenHome := range []string{"", filepath.Join(home, "private-missing-home")} {
			t.Setenv("HOME", brokenHome)
			err := SetAutomaticUpdates(t.Context(), "1.0.0", false)
			if err == nil || errors.Is(err, ErrUnmanagedInstallation) {
				t.Fatalf("lookup failure reported as successful disable or unmanaged installation: %v", err)
			}
			if got := err.Error(); got != "cannot locate the private OpenAI CLI installation; check the installation and retry" {
				t.Fatalf("unexpected diagnostic: %q", got)
			}
			t.Setenv("HOME", home)
			recovered, err := managedExecutablePath(false)
			if err != nil || recovered != path {
				t.Fatalf("lookup did not recover: %v", err)
			}
			// Reopen the saved settings, as a later invocation would.
			changeTestUpdateMode(t, installation, automaticUpdates, automaticUpdates)
		}
		return
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".openai", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	installed := filepath.Join(bin, "openai")
	if err := os.WriteFile(installed, data, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("OPENAI_CLI_TEST_UPDATE_LOOKUP", "1")
	command := exec.CommandContext(t.Context(), installed, "-test.run=^TestDisableUpdatesLookupFailure$")
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("installed fixture: %v\n%s", err, output)
	}
}

func TestDisableUpdatesUnmanagedInstallation(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	if err := SetAutomaticUpdates(t.Context(), "1.0.0", false); err != nil {
		t.Fatalf("confirmed unmanaged disable: %v", err)
	}
}
