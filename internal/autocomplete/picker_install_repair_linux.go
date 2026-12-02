//go:build linux

package autocomplete

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

func writePickerScriptForProfile(ctx context.Context, root *os.Root, name string, data []byte, repairOnly bool) (pickerFileSnapshot, error) {
	renameErr := preflightPickerProfileRename()
	if renameErr == nil {
		return writePickerScript(ctx, root, name, data)
	}
	if err := ctx.Err(); err != nil {
		return pickerFileSnapshot{}, err
	}
	if !repairOnly {
		return pickerFileSnapshot{}, renameErr
	}
	return writePickerRepairScript(ctx, root, name, data)
}

func pickerRepairDirectory(name string) string {
	digest := sha256.Sum256([]byte(name))
	return fmt.Sprintf(".openai-picker-repair-%x", digest[:16])
}

// A stopped repair can find its private stage directly from the public inode.
// Bind the marker to its own inode so copying its bytes cannot transfer ownership.
func pickerRepairMarkerName(script os.FileInfo) string {
	st := script.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("replacement-%x-%x-%x", st.Dev, st.Ino, script.ModTime().UnixNano())
}

func pickerRepairMarker(name, stage string, script, marker os.FileInfo) []byte {
	st := marker.Sys().(*syscall.Stat_t)
	return fmt.Appendf(nil, "%s\nopenai picker repair v1\n%s\n%s\n%x-%x\n", stage, name, pickerRepairMarkerName(script), st.Dev, st.Ino)
}

func writePickerRepairScript(ctx context.Context, root *os.Root, name string, data []byte) (published pickerFileSnapshot, err error) {
	if !filepath.IsLocal(name) || filepath.Base(name) != name || name == "." {
		return published, os.ErrInvalid
	}
	dir := pickerRepairDirectory(name)
	createErr := createPickerRecoveryDirectory(root, dir)
	if createErr != nil && !errors.Is(createErr, os.ErrExist) {
		return published, createErr
	}
	scratch, err := openPickerRecoveryDirectory(root, dir)
	if err != nil {
		return published, err
	}
	defer scratch.Close()
	if createErr == nil {
		defer func() { err = errors.Join(err, removePickerRepairDirectory(root, scratch, dir)) }()
	}

	stageName := "stage-" + rand.Text()
	var stage, marker pickerFileSnapshot
	var markerName string
	defer func() {
		// After publication, only private replacement can safely retire the stage.
		if err != nil && published.info == nil {
			if marker.info != nil {
				err = errors.Join(err, removePickerSnapshot(context.Background(), scratch, markerName, marker))
			}
			if stage.info != nil {
				err = errors.Join(err, removePickerSnapshot(context.Background(), scratch, stageName, stage))
			}
		}
	}()
	f, err := scratch.OpenFile(stageName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return published, err
	}
	stage, err = finishPickerScriptFile(ctx, f, data)
	if err != nil {
		return published, err
	}
	markerName = pickerRepairMarkerName(stage.info)
	f, err = scratch.OpenFile(markerName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return published, err
	}
	inert, err := f.Stat()
	if err != nil {
		return published, errors.Join(err, f.Close())
	}
	marker, err = finishPickerScriptFile(ctx, f, pickerRepairMarker(name, stageName, stage.info, inert))
	if err != nil {
		return published, err
	}
	if err := checkPickerSnapshot(ctx, scratch, stageName, stage); err != nil {
		return published, err
	}
	if err := checkPickerSnapshot(ctx, scratch, markerName, marker); err != nil {
		return published, err
	}
	from, err := scratch.Open(".")
	if err != nil {
		return published, err
	}
	defer from.Close()
	to, err := root.Open(".")
	if err != nil {
		return published, err
	}
	defer to.Close()
	if err := ctx.Err(); err != nil {
		return published, err
	}
	if err := unix.Linkat(int(from.Fd()), stageName, int(to.Fd()), name, 0); err != nil {
		return published, err
	}
	// Once linked, finish private replacement even when the caller cancels.
	// Ordinary unlink of the original alias can break the public name on WSL 1.
	published = stage
	_, err = retirePickerRepairAlias(context.Background(), root, scratch, name, stageName, stage, marker)
	if err != nil {
		return published, fmt.Errorf("finish private script staging: %w", err)
	}
	return published, nil
}

// Only a verified repair pair may have two links. Normal reads still require one.
func checkPickerRepairAlias(file *os.File) error {
	if err := checkPickerFileMode(file); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Nlink != 2 {
		return errPickerInstallChanged
	}
	_, err = pickerLinuxSecurityLabel(file)
	return err
}

func retirePickerRepairAlias(ctx context.Context, root, scratch *os.Root, name, stageName string, stage, marker pickerFileSnapshot) (bool, error) {
	for _, alias := range []struct {
		root *os.Root
		name string
	}{{root, name}, {scratch, stageName}} {
		actual, err := readPickerFileWithMetadata(ctx, alias.root, alias.name, checkPickerRepairAlias)
		if err != nil || actual.info == nil || !os.SameFile(stage.info, actual.info) || !bytes.Equal(actual.data, stage.data) {
			return false, errors.Join(errPickerInstallChanged, err)
		}
	}
	markerName := pickerRepairMarkerName(stage.info)
	if err := checkPickerSnapshot(ctx, scratch, markerName, marker); err != nil {
		return false, err
	}
	if err := scratch.Rename(markerName, stageName); err != nil {
		return false, err
	}
	return true, removePickerSnapshot(ctx, scratch, stageName, marker)
}

func removePickerRepairDirectory(root, scratch *os.Root, name string) error {
	opened, err := scratch.Stat(".")
	if err != nil {
		return err
	}
	current, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return errPickerInstallChanged
	}
	// A concurrent file replacement must never become eligible for removal.
	parent, err := root.Open(".")
	if err != nil {
		return err
	}
	defer parent.Close()
	err = unix.Unlinkat(int(parent.Fd()), name, unix.AT_REMOVEDIR)
	if errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST) {
		return nil
	}
	return err
}

// A failed ordinary read can represent an interrupted WSL repair. Retire
// only a complete, bound pair for the script named by the installed profile.
func resumePickerScriptRepair(ctx context.Context, root *os.Root, options PickerInstallation, block pickerInstalledBlock) (bool, error) {
	name := filepath.Base(block.Script)
	current, err := root.Lstat(name)
	if err != nil || !current.Mode().IsRegular() || !pickerInstallOwned(current) || current.Sys().(*syscall.Stat_t).Nlink != 2 {
		return false, nil
	}
	scratch, err := openPickerRecoveryDirectory(root, pickerRepairDirectory(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer scratch.Close()
	marker, err := readPickerFile(ctx, scratch, pickerRepairMarkerName(current))
	if err != nil || marker.info == nil {
		return false, err
	}
	stage, _, _ := strings.Cut(string(marker.data), "\n")
	suffix, ok := strings.CutPrefix(stage, "stage-")
	if marker.info.Mode().Perm() != 0600 || !ok || len(suffix) < 26 || strings.Trim(suffix, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") != "" ||
		!bytes.Equal(marker.data, pickerRepairMarker(name, stage, current, marker.info)) {
		return false, errPickerInstallChanged
	}
	active, err := readPickerFileWithMetadata(ctx, root, name, checkPickerRepairAlias)
	if err != nil || active.info == nil || !os.SameFile(current, active.info) || !validInstalledPickerScript(options, block, active.data) {
		return false, errors.Join(errPickerInstallChanged, err)
	}
	return retirePickerRepairAlias(ctx, root, scratch, name, stage, active, marker)
}
