//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/testutil/console"
	"golang.org/x/sys/windows"
)

func TestMainDispatchExploreWindowsGuideCancel(t *testing.T) {
	testExploreWindows(t, []string{"--guide", "files", "get"}, 130, "", func(input, output *os.File, wait func(string)) {
		wait("Guided input")
		writeTokenizerRestorationRecord(t, input, 3)
	})
}

func TestMainDispatchExploreWindowsGuidePrint(t *testing.T) {
	const command = "files get --file-id demo"
	testExploreWindows(t, []string{"--guide", "files", "get"}, 0, command, func(input, output *os.File, wait func(string)) {
		wait("--file-id")
		// The owner has redirected standard handles. Use its private console
		// for the shared native fixture writer.
		if err := windows.SetStdHandle(windows.STD_INPUT_HANDLE, windows.Handle(input.Fd())); err != nil {
			t.Fatal(err)
		}
		send := func(key, ch uint16, controls uint32) {
			t.Helper()
			record := terminal.ConsoleInputRecord{EventType: windows.KEY_EVENT, KeyDown: 1, Repeat: 1, VirtualKey: key, Character: ch, ControlState: controls}
			if n, err := console.WriteRecords([]terminal.ConsoleInputRecord{record}); err != nil || n != 1 {
				t.Fatalf("writing guide key: count=%d error=%v", n, err)
			}
		}
		for _, ch := range "demo" {
			send(uint16(ch-'a'+'A'), uint16(ch), 0)
		}
		wait("> demo")
		send('R', 18, 0x8) // Ctrl+R
		wait("Ctrl+S run")
		send(13, 13, 0) // Enter prints the reviewed command.
	})
}

// A classic console handle can resize the main screen while the CLI is on
// the alternate screen. Resize the terminal itself, as a terminal host does.
func TestMainDispatchExploreWindowsGuideResize(t *testing.T) {
	adminConsoleTestWorker(t, t.Name(), "", func(t *testing.T) {
		executable, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		session := startWindowsPTY(t, executable,
			[]string{"-test.run=^TestMainDispatchProcess$", "--", "openai", "explore", "--guide", "files", "get"},
			[]string{"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=http://127.0.0.1:1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_CLI_NO_AUTO_UPDATE=1"})
		// Observe only fresh output after each interaction. Old frames cannot
		// satisfy the checks for a restored form or a retained value.
		wait := func(start int, marker string) {
			t.Helper()
			deadline := time.Now().Add(10 * time.Second)
			for !strings.Contains(ansi.Strip(session.capture.text()[start:]), marker) {
				if time.Now().After(deadline) {
					t.Fatalf("guide did not render %q", marker)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		resize := func(size windows.Coord, marker string) {
			t.Helper()
			start := len(session.capture.text())
			if err := windows.ResizePseudoConsole(session.console, size); err != nil {
				t.Fatal(err)
			}
			wait(start, marker)
		}
		wait(0, "Ctrl+R review")
		start := len(session.capture.text())
		session.write(t, "file ID", "demo")
		wait(start, "demo")
		resize(windows.Coord{X: 30, Y: 8}, "Resize to 40")
		resize(windows.Coord{X: 120, Y: 40}, "Ctrl+R review")
		start = len(session.capture.text())
		session.write(t, "review", "\x12")
		wait(start, "--file-id demo")
		wait(start, "Ctrl+S run")
		session.write(t, "print", "\r")
		session.finish(t)
	})
}
