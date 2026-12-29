package updatenotice

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func addUpdateACL(t *testing.T, path, right string) {
	t.Helper()
	out, err := exec.Command("/bin/chmod", "+a", "everyone allow "+right, path).CombinedOutput()
	require.NoError(t, err, "%s", out)
	t.Cleanup(func() { _ = exec.Command("/bin/chmod", "-N", path).Run() })
}

func TestDarwinSystemVerifier(t *testing.T) {
	const script = `#!/bin/sh
echo checked >> "$HOME/probes"
if [ "$1" = attestation ]; then
    test "${16}" = --help
else
    echo original
fi
`
	for _, scenario := range []string{"regular", "linked", "file mode", "directory mode", "file ACL", "ancestor ACL", "hard link", "link target", "link traversal", "replaced"} {
		t.Run(scenario, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			t.Setenv("HOME", home)
			t.Setenv("OPENAI_CLI_HOMEBREW_SETUP", "")
			bin := filepath.Join(home, "tools", "bin")
			require.NoError(t, os.MkdirAll(bin, 0700))
			gh := filepath.Join(bin, "gh")
			require.NoError(t, os.WriteFile(gh, []byte(script), 0700))
			t.Setenv("PATH", bin)
			path := systemUpdateVerifier()
			require.Equal(t, gh, path)
			switch scenario {
			case "file mode":
				require.NoError(t, os.Chmod(gh, 0777))
			case "directory mode":
				require.NoError(t, os.Chmod(bin, 0777))
			case "file ACL":
				addUpdateACL(t, gh, "write")
			case "ancestor ACL":
				addUpdateACL(t, filepath.Dir(bin), "delete_child")
			case "hard link":
				require.NoError(t, os.Link(gh, filepath.Join(home, "alias")))
			case "replaced":
				require.NoError(t, os.Rename(gh, gh+".old"))
				require.NoError(t, os.WriteFile(gh, []byte(script), 0700))
				addUpdateACL(t, gh, "append")
			case "linked", "link target", "link traversal":
				dir := filepath.Join(home, "tools", "keg")
				require.NoError(t, os.Mkdir(dir, 0700))
				require.NoError(t, os.Rename(gh, filepath.Join(dir, "gh")))
				target := "../keg/gh"
				if scenario == "link target" {
					addUpdateACL(t, dir, "write")
				}
				if scenario == "link traversal" {
					require.NoError(t, os.Mkdir(filepath.Join(bin, "shared"), 0700))
					require.NoError(t, os.Chmod(filepath.Join(bin, "shared"), 0777))
					target = "shared/../" + target
				}
				require.NoError(t, os.Symlink(target, gh))
			}

			cache, err := openCache(t.Context(), filepath.Join(home, "work"))
			require.NoError(t, err)
			defer cache.close()
			d := &releaseDelivery{verifier: path}
			defer d.closeVerifier()
			if scenario != "regular" && scenario != "linked" {
				require.Empty(t, systemUpdateVerifier())
				require.NotEqual(t, "ready", archiveVerifierStatus())
				require.Error(t, d.checkVerifier(t.Context(), cache))
				require.NoFileExists(t, filepath.Join(home, "probes"))
				return
			}
			require.Equal(t, "ready", archiveVerifierStatus())
			require.NoError(t, d.checkVerifier(t.Context(), cache))
			snapshot := d.verifier
			require.NotEqual(t, gh, snapshot)
			require.NoError(t, os.Remove(gh))
			require.NoError(t, os.WriteFile(gh, []byte("#!/bin/sh\necho changed\n"), 0700))
			cmd, err := d.verifierCommand(t.Context(), cache.directory, "version")
			require.NoError(t, err)
			output, err := cmd.Output()
			require.NoError(t, err)
			require.Equal(t, "original\n", string(output))
			if scenario == "linked" {
				require.NoError(t, os.Rename(snapshot, snapshot+".old"))
				require.NoError(t, os.WriteFile(snapshot, []byte(script), 0700))
				_, err := d.verifierCommand(t.Context(), cache.directory, "version")
				require.Error(t, err)
				d.closeVerifier()
				require.FileExists(t, snapshot)
				return
			}
			d.closeVerifier()
			require.NoFileExists(t, snapshot)
		})
	}
}
