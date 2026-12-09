//go:build windows

package main

import (
	"os"
	"testing"
	"unsafe"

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

		// Resize only the viewport. Windows does not always deliver a buffer
		// resize event for this change. The draft must survive both transitions.
		var info windows.ConsoleScreenBufferInfo
		if err := windows.GetConsoleScreenBufferInfo(windows.Handle(output.Fd()), &info); err != nil {
			t.Fatal(err)
		}
		resize := func(rect windows.SmallRect) {
			t.Helper()
			setWindow := windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleWindowInfo")
			if ok, _, err := setWindow.Call(output.Fd(), 1, uintptr(unsafe.Pointer(&rect))); ok == 0 {
				t.Fatal(err)
			}
		}
		small := info.Window
		small.Bottom = small.Top + 10
		resize(small)
		wait("Resize to 40")
		resize(info.Window)
		wait("> demo")
		send('R', 18, 0x8) // Ctrl+R
		wait("Ctrl+S run")
		send(13, 13, 0) // Enter prints the reviewed command.
	})
}
