package privatefile

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestPrivateMediaVolumeQueryFailure(t *testing.T) {
	require.False(t, hasPersistentACLs(windows.InvalidHandle))
}

func TestPrivateMediaLoopbackSMB(t *testing.T) {
	// Use only a hosted runner's own temp directory and existing loopback
	// share. Never create a share or change machine-wide settings.
	if os.Getenv("RUNNER_ENVIRONMENT") != "github-hosted" {
		t.Skip("requires a GitHub-hosted Windows runner")
	}
	local := t.TempDir()
	volume := filepath.VolumeName(local)
	if len(volume) != 2 || volume[1] != ':' {
		t.Skip("temporary directory is not on a local drive")
	}
	unc := "\\\\localhost\\" + volume[:1] + "$" + local[len(volume):]
	if _, err := os.Stat(unc); err != nil {
		t.Skipf("loopback SMB share unavailable: %v", err)
	}
	// Exercise the image preflight and download staging creation paths.
	probe, err := CreatePath(filepath.Join(unc, "probe"))
	require.NoError(t, err)
	defer probe.Close()
	fileperms.AssertPrivate(t, probe)
	require.FileExists(t, filepath.Join(local, "probe"))

	root, err := os.OpenRoot(unc)
	require.NoError(t, err)
	defer root.Close()
	stage, err := Create(root, "stage")
	require.NoError(t, err)
	fileperms.AssertPrivate(t, stage)
	require.NoError(t, stage.Close())

	fileperms.GrantRead(t, filepath.Join(local, "stage"), false)
	exposed, err := root.Open("stage")
	require.NoError(t, err)
	defer exposed.Close()
	require.ErrorIs(t, Check(exposed), errPermissions)
}
