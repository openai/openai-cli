package images

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

// Exercise the same folder selection and submission path as the event loop.
func TestImagePickerSaveFolderInvalidUTF8(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix byte-valued filenames")
	}
	for _, shell := range []string{"bash", "zsh", "pwsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			m := pickerForTest(t)
			m.shell = shell
			dir := filepath.Join(t.TempDir(), "synthetic-\x9b2J")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatalf("Mkdir(%q): %v", dir, err)
			}
			t.Chdir(dir)
			pickerFinishFolderCommand(m, m.activateFolder("folder-current"))
			if m.settings.outputDir != dir {
				t.Fatalf("Current folder = %q, want %q", m.settings.outputDir, dir)
			}
			pickerFinishFolderCommand(m, m.submitWithFolder(true))
			if !m.result.PrintOnly {
				t.Fatal("submitWithFolder(true) did not select print-only")
			}
			var output, diagnostics bytes.Buffer
			state := filepath.Join(t.TempDir(), "state.json")
			err := finishImagePickerSelection(t.Context(), &output, &diagnostics, state, &m.result)
			if shell == "pwsh" {
				if err == nil || output.Len() != 0 {
					t.Errorf("PowerShell print = (%q, %v), want no output and error", output.String(), err)
				}
				// Printing is optional during generation; keep the exact path.
				m.result.PrintOnly = false
				err = finishImagePickerSelection(t.Context(), &output, &diagnostics, state, &m.result)
				if output.Len() != 0 {
					t.Errorf("PowerShell generation output = %q, want empty", output.String())
				}
			} else if output.Len() == 0 {
				t.Error("finishImagePickerSelection produced no command")
			}
			if err != nil {
				t.Errorf("finishImagePickerSelection(%q) = %v, want nil", shell, err)
			}
			if !utf8.Valid(output.Bytes()) || bytes.Contains(output.Bytes(), []byte{0x9b, '2', 'J'}) {
				t.Errorf("finishImagePickerSelection(%q) emitted unsafe output %q", shell, output.String())
			}
			if m.result.settings.outputDir != dir {
				t.Errorf("submitted directory = %q, want %q", m.result.settings.outputDir, dir)
			}
			if m.result.draftSaved || !strings.Contains(diagnostics.String(), "Could not save the draft.") {
				t.Errorf("persistence = (%t, %q), want rejected draft and warning", m.result.draftSaved, diagnostics.String())
			}
		})
	}
}
