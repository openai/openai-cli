//go:build linux

package autocomplete

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"
)

type pickerCancelDuringRepairStage struct {
	context.Context
	directory string
}

func (ctx pickerCancelDuringRepairStage) Err() error {
	entries, _ := os.ReadDir(ctx.directory)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "stage-") {
			return context.Canceled
		}
	}
	return ctx.Context.Err()
}

func TestPickerPrivateRepairPreparation(t *testing.T) {
	for _, test := range []string{"empty directory", "partial stage", "partial marker", "canceled stage", "occupied public name"} {
		t.Run(test, func(t *testing.T) {
			root, err := os.OpenRoot(t.TempDir())
			require.NoError(t, err)
			defer root.Close()
			const name = "picker-fixture.bash"
			data := []byte("complete synthetic script\n")
			dir := pickerRepairDirectory(name)
			var kept string
			switch test {
			case "empty directory", "partial stage", "partial marker":
				require.NoError(t, root.Mkdir(dir, 0700))
				if test != "empty directory" {
					// An interrupted attempt or another writer owns these bytes.
					if test == "partial stage" {
						kept = filepath.Join(dir, "stage-"+rand.Text())
					} else {
						kept = filepath.Join(dir, "replacement-1-2-3")
					}
					require.NoError(t, root.WriteFile(kept, []byte(test), 0600))
				}
			case "canceled stage":
				ctx := pickerCancelDuringRepairStage{t.Context(), filepath.Join(root.Name(), dir)}
				snapshot, err := writePickerRepairScript(ctx, root, name, data)
				require.ErrorIs(t, err, context.Canceled)
				require.Nil(t, snapshot.info)
				_, err = root.Lstat(name)
				require.ErrorIs(t, err, os.ErrNotExist)
				_, err = root.Lstat(dir)
				require.ErrorIs(t, err, os.ErrNotExist)
			case "occupied public name":
				require.NoError(t, root.WriteFile(name, []byte(test), 0600))
				before, err := readPickerFile(t.Context(), root, name)
				require.NoError(t, err)
				snapshot, err := writePickerRepairScript(t.Context(), root, name, data)
				require.ErrorIs(t, err, os.ErrExist)
				require.Nil(t, snapshot.info)
				require.NoError(t, checkPickerSnapshot(t.Context(), root, name, before))
				_, err = root.Lstat(dir)
				require.ErrorIs(t, err, os.ErrNotExist)
				return
			}
			for range 2 {
				snapshot, err := writePickerRepairScript(t.Context(), root, name, data)
				require.NoError(t, err)
				require.NoError(t, checkPickerSnapshot(t.Context(), root, name, snapshot))
				require.Equal(t, data, snapshot.data)
				require.NoError(t, root.Remove(name))
				if kept != "" {
					b, err := root.ReadFile(kept)
					require.NoError(t, err)
					require.Equal(t, test, string(b))
				}
			}
		})
	}
}

func TestPickerResumePrivateRepair(t *testing.T) {
	for _, test := range []string{"committed link", "copied marker", "changed script", "missing marker", "healthy script with unrelated file"} {
		t.Run(test, func(t *testing.T) {
			options := pickerInstallFixture(t, CompletionStyleBash)
			script := seedNativePickerInstallation(t, options)
			name := filepath.Base(script)
			root, err := os.OpenRoot(options.Directory)
			require.NoError(t, err)
			defer root.Close()
			dir := pickerRepairDirectory(name)
			if test == "healthy script with unrelated file" {
				require.NoError(t, root.WriteFile(dir, []byte("unrelated"), 0600))
				result, err := InstallPicker(t.Context(), options)
				require.NoError(t, err)
				require.False(t, result.Changed)
				got, err := root.ReadFile(dir)
				require.NoError(t, err)
				require.Equal(t, "unrelated", string(got))
				return
			}
			profile, err := os.ReadFile(options.Profile)
			require.NoError(t, err)
			original, err := readPickerFile(t.Context(), root, name)
			require.NoError(t, err)
			require.NoError(t, root.Mkdir(dir, 0700))
			scratch, err := root.OpenRoot(dir)
			require.NoError(t, err)
			defer scratch.Close()
			stageName := "stage-" + rand.Text()
			require.NoError(t, root.Link(name, filepath.Join(dir, stageName)))
			markerName := pickerRepairMarkerName(original.info)
			if test != "missing marker" {
				require.NoError(t, scratch.WriteFile(markerName, nil, 0600))
				identity, err := scratch.Stat(markerName)
				require.NoError(t, err)
				b := pickerRepairMarker(name, stageName, original.info, identity)
				require.NoError(t, scratch.WriteFile(markerName, b, 0600))
				if test == "copied marker" {
					require.NoError(t, scratch.Rename(markerName, "previous-marker"))
					require.NoError(t, scratch.WriteFile(markerName, b, 0600))
				}
			}
			if test == "changed script" {
				require.NoError(t, root.WriteFile(name, []byte("later content"), 0600))
			}

			result, err := InstallPicker(t.Context(), options)
			if test == "committed link" {
				require.NoError(t, err)
				require.True(t, result.Changed)
				require.NoError(t, checkPickerSnapshot(t.Context(), root, name, original))
				entries, err := os.ReadDir(scratch.Name())
				require.NoError(t, err)
				require.Empty(t, entries)
				next, err := InstallPicker(t.Context(), options)
				require.NoError(t, err)
				require.False(t, next.Changed)
			} else {
				require.Error(t, err)
				require.False(t, result.Changed)
				info, err := scratch.Lstat(stageName)
				require.NoError(t, err)
				require.True(t, os.SameFile(info, original.info))
				require.EqualValues(t, 2, info.Sys().(*syscall.Stat_t).Nlink)
			}
			current, err := os.ReadFile(options.Profile)
			require.NoError(t, err)
			require.Equal(t, profile, current)
		})
	}
}
