package updatenotice

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestDarwinUpdateCache(t *testing.T) {
	t.Setenv("OPENAI_CLI_NO_AUTO_UPDATE", "")
	t.Setenv("OPENAI_CLI_NO_UPDATE_CHECK", "")
	t.Setenv("OPENAI_CLI_VERSION_PIN", "")
	image := buildUpdateFixture(t, t.TempDir(), "1.0.1")
	old := []byte("current installation")
	for _, scenario := range []string{"directory", "bin", ".lock", stateName, updateModeName, "next", "installation", "late ACL", "changed pair", "missing receipt", "stale receipt", "open descriptor"} {
		t.Run(scenario, func(t *testing.T) {
			i := updateTestInstallation(t, old)
			changeTestUpdateMode(t, i, "", automaticUpdates)
			d := &syntheticDelivery{selected: syntheticSelection(), content: image}
			w := updateWorker{installation: i, current: "1.0.0", now: time.Now(), delivery: d}
			require.NoError(t, w.run(t.Context()))
			require.Equal(t, 1, d.prepareCalls)
			dir := i.stateDirectory()
			next := filepath.Join(dir, "next")
			want := old
			switch scenario {
			case "directory":
				addUpdateACL(t, dir, "delete_child")
			case "bin":
				addUpdateACL(t, filepath.Dir(i.path), "writeextattr")
			case "installation":
				addUpdateACL(t, i.path, "write")
			case "late ACL":
				d.beforeValidation = func() { addUpdateACL(t, dir, "write") }
			case "changed pair":
				replacement := append(bytes.Clone(image), 1)
				require.NoError(t, os.WriteFile(next, replacement, 0700))
				f, err := os.Open(next)
				require.NoError(t, err)
				require.True(t, binaryIdentity(f, d.selected.Version, d.selected.Commit))
				require.NoError(t, f.Close())
				path := filepath.Join(dir, stateName)
				raw, err := os.ReadFile(path)
				require.NoError(t, err)
				var state updateState
				require.NoError(t, json.Unmarshal(raw, &state))
				state.Pending.BinaryHash = fmt.Sprintf("%x", sha256.Sum256(replacement))
				raw, err = json.Marshal(state)
				require.NoError(t, err)
				require.NoError(t, os.WriteFile(path, raw, 0600))
			case "missing receipt":
				require.NoError(t, unix.Removexattr(filepath.Dir(i.path), preparationAttribute))
			case "stale receipt":
				require.NoError(t, unix.Setxattr(filepath.Dir(i.path), preparationAttribute, make([]byte, sha256.Size), 0))
			case "open descriptor":
				want = image
				addUpdateACL(t, next, "readattr")
				writer, err := os.OpenFile(next, os.O_WRONLY, 0)
				require.NoError(t, err)
				defer writer.Close()
				require.NoError(t, w.run(t.Context()))
				_, err = writer.WriteAt([]byte("changed"), 0)
				require.NoError(t, err)
			default:
				addUpdateACL(t, filepath.Join(dir, scenario), "write")
			}
			if scenario != "open descriptor" {
				require.Error(t, w.run(t.Context()))
			}
			got, err := os.ReadFile(i.path)
			require.NoError(t, err)
			require.True(t, bytes.Equal(got, want))
			require.NoFileExists(t, filepath.Join(dir, "next.tmp"))
		})
	}
}
