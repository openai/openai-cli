package terminal

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func shellByteValues() []string {
	values := []string{"synthetic-\x9b2J", "\xff", "\xc0\xaf", "\xed\xa0\x80", "\xf4\x90\x80\x80",
		"\xe2\x82", "雪\xff🐈", "\ufffd\xff", "\x9babcdef", "\x9b'\\\n\u0085\u202e",
		"\xff$(touch NOT_RUN); `touch NOT_RUN`", ""}
	var all strings.Builder
	for b := 1; b < 256; b++ {
		values = append(values, string([]byte{byte(b)}))
		all.WriteByte(byte(b))
	}
	return append(values, all.String())
}

func TestFormatCommandInvalidUTF8(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish", "pwsh"} {
		t.Run(shell, func(t *testing.T) {
			for _, value := range shellByteValues() {
				command := FormatCommand([]string{"images", "generate", "--output-dir", value}, shell)
				if shell == "pwsh" && !utf8.ValidString(value) {
					if command != "" || PowerShellQuote(value) != "" {
						t.Errorf("PowerShell quoting(%q) = %q, want unrepresentable command omitted", value, command)
					}
					continue
				}
				if command == "" || !safeQuotedCommand(command) {
					t.Errorf("FormatCommand(%q, %q) = %q, want nonempty terminal-safe command", value, shell, command)
				}
			}
		})
	}
}

func safeQuotedCommand(command string) bool {
	if !utf8.ValidString(command) {
		return false
	}
	for _, r := range command {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

// Real shells must reconstruct the original argument bytes, not replacement
// characters. Every command calls a local printf function, never the API.
func TestShellInvalidUTF8RoundTrip(t *testing.T) {
	for _, shell := range []string{"bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			binary, err := exec.LookPath(shell)
			if err != nil {
				if strings.Contains(","+os.Getenv("OPENAI_CLI_REQUIRE_NATIVE_SHELLS")+",", ","+shell+",") {
					t.Fatalf("required shell %s unavailable: %v", shell, err)
				}
				t.Skipf("%s unavailable: %v", shell, err)
			}
			for _, locale := range []string{"C", "C.UTF-8"} {
				t.Run(locale, func(t *testing.T) {
					arguments := append([]string{"images", "generate", "--output-dir"}, shellByteValues()...)
					// Keep long prompts byte-exact too. Feed shell source on stdin
					// so the OS's argv-size limit is not part of this test.
					arguments = append(arguments, strings.Repeat("雪🐈", 1<<17)+"\xff\x9b2J")
					command := FormatCommand(arguments, shell)
					prefix := "openai() { printf '%s\\0' \"$@\"; }\n"
					flags := []string{"--noprofile", "--norc", "-s"}
					if shell == "zsh" {
						flags = []string{"-f", "-s"}
					} else if shell == "fish" {
						flags = []string{"--no-config"}
						prefix = "function openai; printf '%s\\0' $argv; end\n"
					}
					process := exec.Command(binary, flags...)
					process.Stdin = strings.NewReader(prefix + command)
					process.Dir = t.TempDir()
					process.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + process.Dir, "LC_ALL=" + locale, "LD_LIBRARY_PATH=" + os.Getenv("LD_LIBRARY_PATH")}
					output, err := process.CombinedOutput()
					want := strings.Join(arguments, "\x00") + "\x00"
					if err != nil || string(output) != want {
						t.Errorf("%s argument round trip (%s) = (%d bytes starting %.100q, %v), want (%d bytes starting %.100q, nil)", shell, locale, len(output), output, err, len(want), want)
					}
					if _, err := os.Stat(process.Dir + "/NOT_RUN"); !os.IsNotExist(err) {
						t.Errorf("shell metacharacter marker stat = %v, want not exist", err)
					}
				})
			}
		})
	}
}

func FuzzFormatCommandTerminalSafety(f *testing.F) {
	for _, value := range shellByteValues() {
		f.Add(value)
	}
	f.Fuzz(func(t *testing.T, value string) {
		for _, shell := range []string{"bash", "zsh", "fish", "pwsh"} {
			command := FormatCommand([]string{"images", "generate", "--output-dir", value}, shell)
			if !safeQuotedCommand(command) || command == "" && (shell != "pwsh" || utf8.ValidString(value)) {
				t.Fatalf("FormatCommand(%q, %q) = %q, want safe output or unsupported PowerShell bytes", value, shell, command)
			}
		}
	})
}
