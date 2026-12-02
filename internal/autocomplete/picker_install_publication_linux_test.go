//go:build linux

package autocomplete

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func logPickerRepairPublication(t *testing.T, options PickerInstallation, path string, want []byte) {
	t.Helper()
	root, err := os.OpenRoot(options.Directory)
	if err == nil {
		observePickerPublishedName(t, "after repair failure", root, filepath.Base(path), want)
		root.Close()
	} else {
		t.Logf("open repair fixture: %v", err)
	}
}

func TestPickerPublicationMethods(t *testing.T) {
	if os.Getenv("OPENAI_CLI_TEST_PICKER_PUBLICATION_METHODS") != "1" {
		t.Skip("Set OPENAI_CLI_TEST_PICKER_PUBLICATION_METHODS=1 to run publication diagnostics")
	}
	want, err := renderInstalledPicker(pickerInstallFixture(t, CompletionStyleBash))
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{"unlink", "pinned", "pinned-sync", "private-unlink", "private-replace", "anonymous"} {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Logf("%s fixture: %v", method, err)
			continue
		}
		if method == "anonymous" {
			err = probeAnonymousPickerPublication(t, root, want)
		} else {
			err = probeNamedPickerPublication(t, root, method, want)
		}
		root.Close()
		if err != nil {
			t.Logf("%s probe: %v", method, err)
		} else {
			// No stage, inode, or directory descriptor survives into this check.
			err := checkPickerChildRead(t.Context(), filepath.Join(root.Name(), "published"), want)
			t.Logf("%s child after close: %v", method, err)
		}
	}
}

func probeNamedPickerPublication(t *testing.T, root *os.Root, method string, want []byte) error {
	stage := "stage"
	if method == "private-unlink" || method == "private-replace" {
		if err := root.Mkdir("scratch", 0700); err != nil {
			return err
		}
		stage = "scratch/stage"
	}
	if err := root.WriteFile(stage, want, 0600); err != nil {
		return err
	}
	if err := root.Link(stage, "published"); err != nil {
		return err
	}
	observePickerPublishedName(t, method+" before removal", root, "published", want)
	var pinned *os.File
	if method == "pinned" || method == "pinned-sync" {
		file, err := root.OpenFile("published", os.O_RDONLY|unix.O_NONBLOCK, 0)
		if err != nil {
			return err
		}
		pinned = file
		defer func() {
			if pinned != nil {
				pinned.Close()
			}
		}()
	}
	if method == "private-replace" {
		// Both operands belong to this new scratch directory. The published
		// name is never a rename destination.
		if err := root.WriteFile("scratch/empty", nil, 0600); err != nil {
			return err
		}
		if err := root.Rename("scratch/empty", stage); err != nil {
			return err
		}
		observePickerPublishedName(t, method+" after scratch rename", root, "published", want)
	}
	if err := root.Remove(stage); err != nil {
		return err
	}
	if method == "private-unlink" || method == "private-replace" {
		if err := root.Remove("scratch"); err != nil {
			return err
		}
	}
	if pinned != nil {
		if method == "pinned-sync" {
			t.Logf("%s sync after unlink: %v", method, pinned.Sync())
		}
		matches, err := pickerProbeFileMatches(pinned, want)
		t.Logf("%s held reader after unlink: matches=%t error=%v", method, matches, err)
		observePickerPublishedName(t, method+" while held", root, "published", want)
		err = pinned.Close()
		pinned = nil
		if err != nil {
			return err
		}
	}
	if method == "unlink" {
		samplePickerPublishedName(t, method+" after removal", root, "published", want)
	} else {
		observePickerPublishedName(t, method+" after close", root, "published", want)
	}
	return nil
}

func probeAnonymousPickerPublication(t *testing.T, root *os.Root, want []byte) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	fd, err := unix.Openat(int(dir.Fd()), ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if err != nil {
		return fmt.Errorf("open unnamed inode (uid=%d): %w", os.Geteuid(), err)
	}
	file := os.NewFile(uintptr(fd), "anonymous-picker-fixture")
	defer func() {
		if file != nil {
			file.Close()
		}
	}()
	if _, err := file.Write(want); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	link := func(name string) error { return unix.Linkat(fd, "", int(dir.Fd()), name, unix.AT_EMPTY_PATH) }
	if err := link("published"); err != nil {
		t.Logf("anonymous empty-path link (uid=%d): %v", os.Geteuid(), err)
		link = func(name string) error {
			return unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), int(dir.Fd()), name, unix.AT_SYMLINK_FOLLOW)
		}
		if err := link("published"); err != nil {
			return fmt.Errorf("link via proc descriptor: %w", err)
		}
	}
	if err := root.WriteFile("occupied", []byte("existing fixture"), 0600); err != nil {
		return err
	}
	before, err := root.Lstat("occupied")
	if err != nil {
		return err
	}
	collision := link("occupied")
	after, err := root.Lstat("occupied")
	if err != nil {
		return err
	}
	contents, err := root.ReadFile("occupied")
	if err != nil {
		return err
	}
	t.Logf("anonymous collision: EEXIST=%t original=%t", errors.Is(collision, os.ErrExist), os.SameFile(before, after) && string(contents) == "existing fixture")
	err = file.Close()
	file = nil
	if err != nil {
		return err
	}
	fresh, err := os.OpenRoot(root.Name())
	if err != nil {
		return err
	}
	defer fresh.Close()
	observePickerPublishedName(t, "anonymous after close", fresh, "published", want)
	return nil
}

// Stop after recovery, a changed inode, or the final measurement. These
// observations do not retry installation or alter its return value.
func samplePickerPublishedName(t *testing.T, label string, root *os.Root, name string, want []byte) {
	info, readable := observePickerPublishedName(t, label, root, name, want)
	if readable || info == nil {
		return
	}
	start := time.Now()
	for _, delay := range []time.Duration{10 * time.Millisecond, 50 * time.Millisecond, 250 * time.Millisecond, time.Second, 3 * time.Second} {
		time.Sleep(delay - time.Since(start))
		next, ok := observePickerPublishedName(t, fmt.Sprintf("%s +%v", label, delay), root, name, want)
		if next == nil || !os.SameFile(info, next) || ok {
			return
		}
	}
}

func observePickerPublishedName(t *testing.T, label string, root *os.Root, name string, want []byte) (os.FileInfo, bool) {
	info, err := root.Lstat(name)
	if err != nil {
		t.Logf("%s: lstat: %v", label, err)
		return nil, false
	}
	if !info.Mode().IsRegular() {
		t.Logf("%s: mode=%s", label, info.Mode())
		return info, false
	}
	st := info.Sys().(*syscall.Stat_t)
	t.Logf("%s: inode=%d links=%d mode=%#o size=%d", label, st.Ino, st.Nlink, st.Mode, st.Size)
	read := func(method string, file *os.File, err error) bool {
		if err != nil {
			t.Logf("%s %s: open: %v", label, method, err)
			return false
		}
		defer file.Close()
		opened, err := file.Stat()
		if err != nil || !os.SameFile(info, opened) {
			t.Logf("%s %s: inconsistent opened identity: %v", label, method, err)
			return false
		}
		matches, err := pickerProbeFileMatches(file, want)
		t.Logf("%s %s: matches=%t read=%v", label, method, matches, err)
		return matches && err == nil
	}
	flags := os.O_RDONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW
	file, err := root.OpenFile(name, flags, 0)
	rooted := read("rooted", file, err)
	file, err = os.OpenFile(filepath.Join(root.Name(), name), flags, 0)
	direct := read("direct", file, err)
	return info, rooted && direct
}

func pickerProbeFileMatches(file *os.File, want []byte) (bool, error) {
	data, err := io.ReadAll(io.NewSectionReader(file, 0, int64(len(want))+1))
	return bytes.Equal(want, data), err
}

func checkPickerChildRead(ctx context.Context, path string, want []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/cat", "--", path)
	cmd.Env = []string{"LC_ALL=C"}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return errors.Join(err, pipe.Close())
	}
	data, readErr := io.ReadAll(io.LimitReader(pipe, int64(len(want))+1))
	closeErr := pipe.Close()
	waitErr := cmd.Wait()
	if err := errors.Join(readErr, closeErr, waitErr, ctx.Err()); err != nil {
		return err
	}
	if !bytes.Equal(data, want) {
		return errors.New("child process read different script bytes")
	}
	return nil
}
