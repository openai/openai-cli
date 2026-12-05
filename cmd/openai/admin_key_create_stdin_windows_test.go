//go:build windows

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	cliterminal "github.com/openai/openai-cli/internal/terminal"
	testconsole "github.com/openai/openai-cli/internal/testutil/console"
	"golang.org/x/sys/windows"
)

const adminKeyConsoleReadMarker = "OPENAI_CLI_TEST_ADMIN_KEY_CONSOLE_READ"

func TestMainAdminKeyCreateCancelsWindowsConsoleStdin(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	home := t.TempDir()
	marker := filepath.Join(home, "console-read")
	destination := filepath.Join(home, "key.json")
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	env := append(keyInventoryEnv(server), adminKeyConsoleReadMarker+"="+marker)
	child, interrupt, verify := windowsInterruptCommandForTest(t, ctx, binary, home, env,
		uint32(windows.STATUS_CONTROL_C_EXIT), "TestAdminKeyCreateWindowsConsoleChildProcess",
		"openai", "--format-error", "json", "admin", "admin-api-keys", "create",
		"--name", "@-", "--secret-output", destination)
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	waited := false
	defer func() {
		if !waited {
			cancel()
			<-done
		}
	}()
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		} else if !os.IsNotExist(err) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			waited = true
			t.Fatalf("console CLI exited before reading stdin: %v: %s", err, stderr.String())
		case <-ctx.Done():
			t.Fatal("console CLI did not read input before the deadline")
		case <-time.After(10 * time.Millisecond):
		}
	}
	started := time.Now()
	if err := interrupt(); err != nil {
		t.Fatal(err)
	}
	waitErr := <-done
	waited = true
	if err := verify(waitErr, stderr.Bytes(), time.Since(started)); err != nil {
		t.Fatal(err)
	}
	if stdout.Len() != 0 || stderr.Len() != 0 || len(requests) != 0 {
		t.Fatal("console cancellation wrote output or dispatched a request")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("canceled Windows console input reserved a destination: %v", err)
	}
}

// Use the same isolated console as the control-event controller. Its stdin
// pipe stays owned by the controller. Only the CLI child reads the console.
func TestAdminKeyCreateWindowsConsoleChildProcess(t *testing.T) {
	marker := os.Getenv(adminKeyConsoleReadMarker)
	if marker == "" {
		return
	}
	separator := slices.Index(os.Args, "--")
	if separator < 0 {
		t.Fatal("missing console CLI arguments")
	}
	input, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	handle := windows.Handle(input.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		t.Fatal(err)
	}
	if err := windows.SetConsoleMode(handle, mode|windows.ENABLE_LINE_INPUT|windows.ENABLE_PROCESSED_INPUT); err != nil {
		t.Fatal(err)
	}
	if err := windows.SetStdHandle(windows.STD_INPUT_HANDLE, handle); err != nil {
		t.Fatal(err)
	}
	os.Stdin = input
	// One key starts a cooked line. The reader waits for Enter or Ctrl+Z.
	records := []cliterminal.ConsoleInputRecord{{EventType: windows.KEY_EVENT, KeyDown: 1, Repeat: 1, VirtualKey: 'X', Character: 'x'}}
	if count, err := testconsole.WriteRecords(records); err != nil || count != 1 {
		t.Fatalf("could not queue console input: count=%d err=%v", count, err)
	}
	go func() {
		deadline := time.Now().Add(7 * time.Second)
		for time.Now().Before(deadline) {
			var queued uint32
			if err := windows.GetNumberOfConsoleInputEvents(handle, &queued); err != nil {
				return
			}
			if queued == 0 {
				_ = os.WriteFile(marker, nil, 0o600)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	os.Args = os.Args[separator+1:]
	main()
}
