//go:build windows

package main

import (
	"context"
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
	testExploreWindows(t, []string{"--full-screen"}, 130, "", func(input, output *os.File, wait func(string)) {
		wait("Explore commands")
		// Send only Ctrl+C. A second key hides a synchronous read during shutdown.
		writeTokenizerRestorationRecord(t, input, 3)
	})
}

// Run each scenario in a private console. Observe actual console cells, never
// the parent process's redirected output or another test's console.
func testExploreWindows(t *testing.T, args []string, wantExit int, wantPrinted string, interact func(input, output *os.File, wait func(string))) {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("OPENAI_EXPLORE_CONSOLE_OWNER") != t.Name() {
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		owner := exec.CommandContext(ctx, helper, "-test.run=^"+t.Name()+"$")
		owner.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
		owner.Env = append(adminConsoleEnvironment(t.TempDir()), "OPENAI_EXPLORE_CONSOLE_OWNER="+t.Name(),
			"OPENAI_BASE_URL=http://127.0.0.1:1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_CLI_NO_AUTO_UPDATE=1")
		owner.WaitDelay = 3 * time.Second
		if out, err := owner.CombinedOutput(); err != nil {
			t.Fatalf("isolated Explore console: %v: %s", err, out)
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
	argv := append([]string{"-test.run=^TestMainDispatchProcess$", "--", "openai", "explore"}, args...)
	child := exec.CommandContext(ctx, helper, argv...)
	child.Env = append(os.Environ(), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
	child.Stdin, child.Stdout, child.Stderr = input, output, output
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	wait := func(marker string) {
		t.Helper()
		for {
			screen, err := readOutputConsole(output)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(screen, marker) {
				return
			}
			select {
			case err := <-done:
				t.Fatalf("Explore exited before showing %q: %v", marker, err)
			case <-ctx.Done():
				t.Fatalf("Explore did not show %q", marker)
			case <-ticker.C:
			}
		}
	}
	interact(input, output, wait)
	if err := <-done; ctx.Err() != nil || child.ProcessState.ExitCode() != wantExit || (err != nil) != (wantExit != 0) {
		t.Fatalf("Explore expected exit %d: error=%v deadline=%v", wantExit, err, ctx.Err())
	}
	if wantPrinted != "" {
		screen, err := readOutputConsole(output)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(screen, wantPrinted) != 1 || strings.Contains(screen, "Review command") {
			t.Fatal("Explore did not print the reviewed command once after closing the guide")
		}
	}
	if after := tokenizerRestorationSnapshot(t, input, output); after != before {
		t.Fatalf("Explore did not restore the console: before=%+v after=%+v", before, after)
	}
}
