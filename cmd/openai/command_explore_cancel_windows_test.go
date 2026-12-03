//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestMainDispatchExploreWindowsCancel(t *testing.T) {
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OPENAI_EXPLORE_CANCEL_CONSOLE_OWNER") != "1" {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		owner := exec.CommandContext(ctx, helper, "-test.run=^TestMainDispatchExploreWindowsCancel$")
		owner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
		owner.Env = append(adminConsoleEnvironment(t.TempDir()), "OPENAI_EXPLORE_CANCEL_CONSOLE_OWNER=1",
			"OPENAI_BASE_URL=http://127.0.0.1:1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_CLI_NO_AUTO_UPDATE=1")
		owner.WaitDelay = 3 * time.Second
		if out, err := owner.CombinedOutput(); err != nil {
			t.Fatalf("isolated Explore cancellation: %v: %s", err, out)
		}
		return
	}

	var pid uint32
	getProcesses := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleProcessList")
	count, _, err := getProcesses.Call(uintptr(unsafe.Pointer(&pid)), 1)
	if count != 1 || pid != uint32(os.Getpid()) {
		t.Fatalf("expected a private console owned by this helper: count=%d error=%v", count, err)
	}
	ownWindowsTestProcessTree(t)
	input, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()

	before := tokenizerRestorationSnapshot(t, input, output)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, helper, "-test.run=^TestMainDispatchProcess$", "--", "openai", "explore", "--full-screen")
	child.Env = append(os.Environ(), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
	child.Stdin, child.Stdout, child.Stderr = input, output, output
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		screen, err := readOutputConsole(output)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(screen, "Explore commands") {
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Explore exited before showing its picker: %v", err)
		case <-ctx.Done():
			t.Fatal("Explore did not show its picker")
		case <-ticker.C:
		}
	}

	writeTokenizerRestorationRecord(t, input, 3) // Send only Ctrl+C. A second key hides a synchronous read during shutdown.
	var exit *exec.ExitError
	if err := <-done; ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 130 {
		t.Fatalf("Explore did not exit 130 after one Ctrl+C: error=%v deadline=%v", err, ctx.Err())
	}
	if after := tokenizerRestorationSnapshot(t, input, output); after != before {
		t.Fatalf("Explore did not restore the console: before=%+v after=%+v", before, after)
	}
}
