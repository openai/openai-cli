package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/terminal"
)

type nativeShell struct {
	name, executable, binary, setKey string
	args                             []string
}

// These checks execute installed shells and the built CLI. They do not cover
// terminal-app rendering, interactive hidden input, or profile installation.
func TestMainNativeShell(t *testing.T) {
	work, binary := buildNativeShellCLI(t)

	shells := []nativeShell{
		{"bash", "bash", "./openai", "export OPENAI_API_KEY='fake-native-shell-key'; ", []string{"--noprofile", "--norc", "-c"}},
		{"zsh", "zsh", "./openai", "export OPENAI_API_KEY='fake-native-shell-key'; ", []string{"-f", "-c"}},
	}
	if runtime.GOOS == "windows" {
		shells = []nativeShell{
			{"cmd", "cmd.exe", `.\openai.exe`, `set "OPENAI_API_KEY=fake-native-shell-key" && `, []string{"/D", "/C"}},
			{"powershell", "powershell.exe", `.\openai.exe`, `$env:OPENAI_API_KEY = 'fake-native-shell-key'; `, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}},
			{"pwsh", "pwsh.exe", `.\openai.exe`, `$env:OPENAI_API_KEY = 'fake-native-shell-key'; `, []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-Command"}},
		}
	}
	required := strings.Split(os.Getenv("OPENAI_CLI_REQUIRE_NATIVE_SHELLS"), ",")
	for _, name := range required {
		if name != "" && !slices.ContainsFunc(shells, func(shell nativeShell) bool { return shell.name == name }) {
			t.Fatalf("required shell %q is not configured on %s", name, runtime.GOOS)
		}
	}
	for _, shell := range shells {
		t.Run(shell.name, func(t *testing.T) {
			path, err := exec.LookPath(shell.executable)
			if err != nil {
				if slices.Contains(required, shell.name) {
					t.Fatalf("required shell %s is unavailable: %v", shell.name, err)
				}
				t.Skipf("%s is not installed", shell.executable)
			}
			shell.executable = path
			if shell.name == "bash" {
				t.Run("file completion Readline", func(t *testing.T) {
					python, err := exec.LookPath("python3")
					if err != nil {
						if slices.Contains(required, "bash") {
							t.Fatalf("required native Bash completion needs Python 3 for its PTY driver: %v", err)
						}
						t.Skip("Python 3 is unavailable; native Bash Readline completion was not tested")
					}
					ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
					defer cancel()
					probe := exec.CommandContext(ctx, python, "-I", "-B", "../../scripts/check-bash-completion.py", filepath.Join(work, binary), path)
					// Let the PTY driver's finally block stop and reap its Bash child.
					probe.Cancel = func() error { return probe.Process.Signal(os.Interrupt) }
					probe.WaitDelay = 7 * time.Second
					out, err := probe.CombinedOutput()
					if err != nil {
						t.Fatalf("native Bash completion failed: %v\n%s", err, out)
					}
					for _, name := range []string{
						"single quoted assigned file", "double quoted assigned file", "escaped assigned file",
						"separate quoted file", "unquoted assigned control", "double quoted apostrophe",
						"UTF-8 midline file with later flag",
					} {
						if !strings.Contains(string(out), "PASS: "+name+"\n") {
							t.Fatalf("native Bash completion did not execute %q:\n%s", name, out)
						}
					}
					t.Logf("%s", out)
				})
			}
			home := t.TempDir()
			executable := filepath.Join(work, binary)
			invocation := "'" + strings.ReplaceAll(executable, "'", "'\\''") + "'"
			if shell.name == "cmd" {
				invocation = `"` + executable + `"`
			} else if shell.name == "powershell" || shell.name == "pwsh" {
				invocation = "& '" + strings.ReplaceAll(executable, "'", "''") + "'"
			}
			if runtime.GOOS != "windows" {
				t.Run("copy typo suggestion with another openai on PATH", func(t *testing.T) {
					testNativeShellDifferentExecutable(t, shell, home, invocation)
				})
			}
			t.Run("installed help uses command name", func(t *testing.T) {
				testNativeShellInstalledInvocation(t, shell, work, home, invocation)
			})
			t.Run("copy local help with implicit lookup enabled", func(t *testing.T) {
				testNativeShellImplicitLookup(t, shell, work, home, invocation)
			})
			for _, flag := range []string{"-h", "--help", "--h"} {
				for _, command := range []string{"", "images generate "} {
					t.Run(command+flag, func(t *testing.T) {
						got := runNativeShell(t, shell, work, home, "not-a-url", shell.binary+" "+command+flag)
						heading := "FLAGS"
						if command == "" {
							heading = "GLOBAL FLAGS"
						}
						if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, heading) {
							t.Fatalf("help failed: %+v", got)
						}
					})
				}
			}
			for _, tc := range []struct{ args, want string }{
				{"help images generate", "COMMON FLAGS"},
				{"help --all images generate", "--output-compression"},
				{"help admin organization audit-logs list", "--limit"},
				{"help admin:organization:audit-logs list", "--limit"},
				{"help --all admin:organization:audit-logs list", "--event-type"},
				{"help setup", "OPENAI_API_KEY"},
			} {
				t.Run(tc.args, func(t *testing.T) {
					got := runNativeShell(t, shell, work, home, "not-a-url", shell.binary+" "+tc.args)
					if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, tc.want) {
						t.Fatalf("help failed: %+v", got)
					}
					if tc.args != "help setup" {
						return
					}
					guide := got.stdout
					if strings.Contains(guide, "Bash or zsh (") || strings.Contains(guide, "PowerShell (") {
						t.Errorf("setup lists platforms unrelated to key entry:\n%s", guide)
					}
					if strings.Contains(guide, "read --silent --global --export") {
						t.Errorf("setup includes Fish instructions for %s", shell.name)
					}
					if runtime.GOOS == "windows" {
						if strings.Contains(guide, "read -rs OPENAI_API_KEY") {
							t.Errorf("setup includes Bash instructions for %s", shell.name)
						}
						guide = strings.Join(strings.Fields(guide), " ")
						start := strings.Index(guide, "run powershell first")
						read := strings.Index(guide, `Read-Host "API key" -AsSecureString`)
						if read < 0 || (start >= 0) != (shell.name == "cmd") || start > read {
							t.Fatalf("incorrect setup instructions for %s:\n%s", shell.name, got.stdout)
						}
						if shell.name == "cmd" {
							testSetupGuideKeyShell(t, executable)
						}
					} else if !strings.Contains(guide, "read -rs OPENAI_API_KEY") || strings.Contains(guide, "Read-Host") {
						t.Errorf("setup must show only Bash or zsh key entry for %s:\n%s", shell.name, guide)
					}
				})
			}
			for _, elsewhere := range []bool{false, true} {
				name, directory, invocation := "copy displayed command", work, shell.binary
				if elsewhere {
					name += " from another directory"
					directory = t.TempDir()
					path := filepath.Join(work, binary)
					if shell.name == "cmd" {
						invocation = `"` + path + `"`
					} else {
						invocation = "'" + strings.ReplaceAll(path, "'", "'\\''") + "'"
						if shell.name == "powershell" || shell.name == "pwsh" {
							invocation = "& '" + strings.ReplaceAll(path, "'", "''") + "'"
						}
					}
				}
				t.Run(name, func(t *testing.T) {
					full := followNativeImageHelp(t, shell, directory, home, invocation)
					for _, link := range []struct{ label, content string }{
						{"Key setup: ", "OPENAI_API_KEY"},
						{"Run $ ", "--api-key=KEY"},
					} {
						var command string
						for line := range strings.SplitSeq(full.stdout, "\n") {
							if after, ok := strings.CutPrefix(strings.TrimSpace(line), link.label); ok {
								command = strings.TrimSuffix(after, " for details.")
								break
							}
						}
						if command == "" {
							t.Fatalf("help lacks a copyable %s command: %+v", link.label, full)
						}
						got := runNativeShell(t, shell, directory, home, "not-a-url", command)
						if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, link.content) {
							t.Fatalf("displayed command %q failed: %+v", command, got)
						}
					}
				})
				for _, full := range []bool{false, true} {
					exampleName, helpArgs, prompt := "copy flag-help image example", " images generate --help", "A tiny cat"
					if full {
						exampleName, helpArgs, prompt = "copy full-help image example", " help --all images generate", "A tiny cat"
					}
					if elsewhere {
						exampleName += " from another directory"
					}
					t.Run(exampleName, func(t *testing.T) {
						testNativeShellImageExample(t, shell, directory, invocation, helpArgs, prompt)
					})
				}
			}
			t.Run("copy request examples", func(t *testing.T) {
				testTaskHelpExamples(t, shell, invocation)
			})
			t.Run("local image commands", func(t *testing.T) {
				var requests atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					requests.Add(1)
					http.Error(w, "unexpected API request", http.StatusInternalServerError)
				}))
				defer server.Close()
				for _, mode := range []string{"off", "on", "off"} {
					got := runNativeShell(t, shell, work, home, server.URL, shell.binary+" images inline "+mode)
					if got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, "Automatic image previews "+mode+".") {
						t.Fatalf("remember inline %s: %+v", mode, got)
					}
					assertNativeShellImagePreference(t, home, mode == "on")
				}
				payload := imageGenerationPNG(t)
				path := filepath.Join(work, "saved preview.png")
				if err := os.WriteFile(path, payload, 0o600); err != nil {
					t.Fatal(err)
				}
				got := runNativeShell(t, shell, work, home, server.URL, shell.binary+` images preview "saved preview.png"`)
				if got.code == 0 || got.stdout != "" || !strings.Contains(got.stderr, "Image previews require a terminal") {
					t.Fatalf("piped preview should fail clearly: %+v", got)
				}
				data, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(data, payload) {
					t.Fatalf("preview changed the saved image: %v", err)
				}
				if requests.Load() != 0 {
					t.Fatalf("local image commands made %d API requests", requests.Load())
				}
			})
			t.Run("redirect", func(t *testing.T) {
				got := runNativeShell(t, shell, work, home, "not-a-url", shell.binary+" --help > help-output.txt")
				if got.code != 0 || got.stdout != "" || got.stderr != "" {
					t.Fatalf("redirect failed: %+v", got)
				}
				output, err := os.ReadFile(filepath.Join(work, "help-output.txt"))
				// Windows PowerShell 5.1 writes redirected text as UTF-16LE.
				if err != nil || (!bytes.Contains(output, []byte("GLOBAL FLAGS")) && !bytes.Contains(output, []byte("G\x00L\x00O\x00B\x00A\x00L\x00 \x00F\x00L\x00A\x00G\x00S\x00"))) {
					t.Fatalf("redirected help is missing: %v", err)
				}
			})
			t.Run("exit status", func(t *testing.T) {
				got := runNativeShell(t, shell, work, home, "http://127.0.0.1:1", shell.binary+" nonexistent-test-command")
				if got.code == 0 {
					t.Fatalf("failed CLI command returned success: %+v", got)
				}
			})
			for _, tc := range []struct{ args, path, response string }{
				{"models list", "/models", `{"object":"list","data":[{"id":"shell-test-model","object":"model","created":1,"owned_by":"test"}]}`},
				{`models retrieve --model "--help"`, "", ""},
				{`models retrieve --model="--help"`, "/models/--help", `{"id":"--help","object":"model","created":1,"owned_by":"test"}`},
			} {
				t.Run(tc.args, func(t *testing.T) {
					var requests atomic.Int32
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						requests.Add(1)
						if r.Method != http.MethodGet || r.URL.Path != tc.path {
							t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
						}
						if r.Header.Get("Authorization") != "Bearer fake-native-shell-key" {
							t.Error("shell environment did not supply the synthetic key")
						}
						w.Header().Set("Content-Type", "application/json")
						io.WriteString(w, tc.response)
					}))
					defer server.Close()
					got := runNativeShell(t, shell, work, home, server.URL, shell.setKey+shell.binary+" --format json "+tc.args)
					if tc.path == "" {
						// Shell quotes do not distinguish a separate switch from missing input.
						if got.code == 0 || requests.Load() != 0 || got.stdout != "" || !strings.Contains(got.stderr, "--option=--help") {
							t.Errorf("ambiguous request must fail before HTTP: code=%d requests=%d stderr=%q", got.code, requests.Load(), got.stderr)
						}
					} else if got.code != 0 || got.stderr != "" || requests.Load() != 1 {
						t.Fatalf("shell request failed: code=%d requests=%d stderr=%q", got.code, requests.Load(), got.stderr)
					}
					if strings.Contains(got.stdout+got.stderr, "fake-native-shell-key") {
						t.Error("output printed the synthetic credential")
					}
				})
			}
		})
	}
}

func TestMainFishImageHelpExamples(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Fish image examples require native Unix Fish")
	}
	path, err := exec.LookPath("fish")
	if err != nil {
		if slices.Contains(strings.Split(os.Getenv("OPENAI_CLI_REQUIRE_NATIVE_SHELLS"), ","), "fish") {
			t.Fatalf("required shell fish is unavailable: %v", err)
		}
		t.Skip("fish is not installed")
	}
	shell := nativeShell{"fish", path, "./openai", "set -gx OPENAI_API_KEY 'fake-native-shell-key'; ", []string{"--no-config", "--private", "-c"}}
	work, binary := buildNativeShellCLI(t)
	for _, elsewhere := range []bool{false, true} {
		directory, invocation := work, shell.binary
		if elsewhere {
			directory = t.TempDir()
			invocation = terminal.FishQuote(filepath.Join(work, binary))
		}
		for _, commandHelp := range []bool{false, true} {
			name, helpArgs := "copy flag-help image example", " images generate --help"
			if commandHelp {
				name, helpArgs = "copy full-help image example", " help --all images generate"
			}
			if elsewhere {
				name += " from another directory"
			}
			t.Run(name, func(t *testing.T) {
				testNativeShellImageExample(t, shell, directory, invocation, helpArgs, "A tiny cat")
			})
		}
	}
}

func TestMainFishHelpInvocation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Fish invocation checks require native Unix Fish")
	}
	path, err := exec.LookPath("fish")
	if err != nil {
		if slices.Contains(strings.Split(os.Getenv("OPENAI_CLI_REQUIRE_NATIVE_SHELLS"), ","), "fish") {
			t.Fatalf("required shell fish is unavailable: %v", err)
		}
		t.Skip("fish is not installed")
	}
	shell := nativeShell{"fish", path, "./openai", "set -gx OPENAI_API_KEY 'fake-native-shell-key'; ", []string{"--no-config", "--private", "-c"}}
	work, binary := buildNativeShellCLI(t)
	home := t.TempDir()
	invocation := "'" + strings.ReplaceAll(filepath.Join(work, binary), "'", "'\\''") + "'"
	t.Run("installed help uses command name", func(t *testing.T) {
		testNativeShellInstalledInvocation(t, shell, work, home, invocation)
	})
	t.Run("copy local help with implicit lookup enabled", func(t *testing.T) {
		testNativeShellImplicitLookup(t, shell, work, home, invocation)
	})
	t.Run("copy typo suggestion with another openai on PATH", func(t *testing.T) {
		testNativeShellDifferentExecutable(t, shell, home, invocation)
	})
}

func testNativeShellDifferentExecutable(t *testing.T, shell nativeShell, home, invocation string) {
	t.Helper()
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "openai"), []byte("#!/bin/sh\nprintf 'wrong executable\\n'\nexit 99\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", other+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, args := range []string{"help admin organization projcts", "admin organization projcts", "help audio:transcriptins"} {
		got := runNativeShell(t, shell, other, home, "http://127.0.0.1:1", invocation+" "+args)
		_, suggestion, found := strings.Cut(got.stderr, "Run this help command to check the spelling.\n  ")
		suggestion, _, _ = strings.Cut(suggestion, "\n")
		if got.code != 3 || !found || !strings.HasPrefix(suggestion, invocation+" help ") {
			t.Fatalf("suggestion changed executable identity: %+v", got)
		}
		copied := runNativeShell(t, shell, other, home, "http://127.0.0.1:1", suggestion)
		if copied.code != 0 || copied.stderr != "" || strings.Contains(copied.stdout, "wrong executable") {
			t.Fatalf("copied suggestion failed: %+v", copied)
		}
	}
}

func followNativeImageHelp(t *testing.T, shell nativeShell, directory, home, invocation string) mainDispatchResult {
	t.Helper()
	short := runNativeShell(t, shell, directory, home, "not-a-url", invocation+" images generate --help")
	_, reference, found := strings.Cut(strings.ReplaceAll(short.stdout, "\r\n", "\n"), "\nALL FLAGS\n")
	command, _, _ := strings.Cut(strings.TrimSpace(reference), "\n")
	if short.code != 0 || short.stderr != "" || !found || !strings.HasSuffix(command, " help --all images generate") {
		t.Fatalf("image help lacks its full reference: %+v", short)
	}
	full := runNativeShell(t, shell, directory, home, "not-a-url", command)
	if full.code != 0 || full.stderr != "" || !strings.Contains(full.stdout, "GLOBAL FLAGS") {
		t.Fatalf("printed command %q failed to open the full reference: %+v", command, full)
	}
	return full
}

func testNativeShellInstalledInvocation(t *testing.T, shell nativeShell, work, home, invocation string) {
	t.Helper()
	t.Setenv("PATH", work+string(os.PathListSeparator)+os.Getenv("PATH"))
	directory := t.TempDir()
	for _, topic := range []string{"", "--help", "images --help", "images generate --help", "help images generate", "help setup"} {
		got := runNativeShell(t, shell, directory, home, "not-a-url", invocation+" "+topic)
		if got.code != 0 || got.stderr != "" || strings.Contains(got.stdout, work) || !strings.Contains(got.stdout, "openai ") {
			t.Fatalf("installed %s includes a path or fails: %+v", topic, got)
		}
	}
	got := followNativeImageHelp(t, shell, directory, home, invocation)
	for line := range strings.SplitSeq(got.stdout, "\n") {
		if command, found := strings.CutPrefix(strings.TrimSpace(line), "Key setup: "); found {
			if command != "openai help setup" {
				t.Fatalf("installed setup-help link = %q", command)
			}
			copied := runNativeShell(t, shell, directory, home, "not-a-url", command)
			if copied.code != 0 || copied.stderr != "" || !strings.Contains(copied.stdout, "OPENAI_API_KEY") {
				t.Fatalf("copied installed help failed: %+v", copied)
			}
			return
		}
	}
	t.Fatalf("no setup-help link: %+v", got)
}

func testNativeShellImplicitLookup(t *testing.T, shell nativeShell, work, home, invocation string) {
	t.Helper()
	t.Setenv("GODEBUG", os.Getenv("GODEBUG")+",execerrdot=0")
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "")
	if err := os.Unsetenv("NoDefaultCurrentDirectoryInExePath"); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	for _, searchPath := range []string{elsewhere, ".", string(os.PathListSeparator) + elsewhere} {
		t.Setenv("PATH", searchPath)
		full := followNativeImageHelp(t, shell, work, home, invocation)
		var command string
		for line := range strings.SplitSeq(full.stdout, "\n") {
			if after, found := strings.CutPrefix(strings.TrimSpace(line), "Key setup: "); found {
				command = after
				break
			}
		}
		if command != shell.binary+" help setup" {
			t.Fatalf("local help with PATH=%q must retain its relative path: %+v", searchPath, full)
		}
		copied := runNativeShell(t, shell, work, home, "not-a-url", command)
		if copied.code != 0 || copied.stderr != "" || !strings.Contains(copied.stdout, "OPENAI_API_KEY") {
			t.Fatalf("copied local help with PATH=%q failed: %+v", searchPath, copied)
		}
	}
}

func buildNativeShellCLI(t *testing.T) (work, binary string) {
	t.Helper()
	work = filepath.Join(t.TempDir(), "CLI with spaces & apostrophe's")
	if err := os.Mkdir(work, 0o700); err != nil {
		t.Fatal(err)
	}
	binary = "openai"
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if copied, err := copyNativeShellCLI(filepath.Join(work, binary)); err != nil {
		t.Fatalf("prebuilt CLI: %v", err)
	} else if copied {
		return work, binary
	}
	copyShellTestCLI(t, filepath.Join(work, binary))
	return work, binary
}

func testNativeShellImageExample(t *testing.T, shell nativeShell, directory, invocation, helpArgs, prompt string) {
	t.Helper()
	home := t.TempDir()
	short := runNativeShell(t, shell, directory, home, "not-a-url", invocation+helpArgs)
	var command string
	for line := range strings.SplitSeq(short.stdout, "\n") {
		if example, found := strings.CutPrefix(strings.TrimSpace(line), "$ "); found && strings.Contains(example, " images generate --prompt ") {
			command = example
			break
		}
	}
	if short.code != 0 || short.stderr != "" || !strings.HasPrefix(command, invocation+" images generate ") {
		t.Fatalf("help must use the invoked executable %q in its image example: %+v", invocation, short)
	}
	var requests atomic.Int32
	payload := imageGenerationPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/images/generations" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var body struct {
			Model, Prompt string
			Inline        json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode synthetic request: %v", err)
		} else if body.Model != "gpt-image-2.6-sunburst" || body.Prompt != prompt {
			t.Errorf("copied example changed its arguments: %+v", body)
		}
		if body.Inline != nil {
			t.Error("local inline flag leaked into the API request")
		}
		if r.Header.Get("Authorization") != "Bearer fake-native-shell-key" {
			t.Error("shell environment did not supply the synthetic key")
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(payload))
	}))
	defer server.Close()
	got := runNativeShell(t, shell, directory, home, server.URL, shell.setKey+command)
	if got.code != 0 || got.stderr != "" || requests.Load() != 1 || !strings.Contains(got.stdout, "Saved image:") {
		t.Fatalf("copied image example failed: code=%d requests=%d stderr=%q", got.code, requests.Load(), got.stderr)
	}
	assertImageGenerationFiles(t, filepath.Join(home, "Downloads", "gpt-images"), got.stdout, 1, payload)
	if _, err := os.Stat(filepath.Join(home, "Downloads", "gpt-images", "cat.png")); err != nil {
		t.Fatalf("copied image example did not save its requested filename: %v", err)
	}
	if strings.Contains(got.stdout+got.stderr, "fake-native-shell-key") {
		t.Error("output printed the synthetic credential")
	}
	t.Run("explicit inline off preserves remembered on", func(t *testing.T) {
		home := t.TempDir()
		got := runNativeShell(t, shell, directory, home, server.URL, invocation+" images inline on")
		if got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, "Automatic image previews on.") {
			t.Fatalf("remember inline on: %+v", got)
		}
		assertNativeShellImagePreference(t, home, true)
		got = runNativeShell(t, shell, directory, home, server.URL, shell.setKey+command+" --inline off")
		if got.code != 0 || got.stderr != "" || requests.Load() != 2 || !strings.Contains(got.stdout, "Saved image:") {
			t.Fatalf("explicit inline off failed: code=%d requests=%d stderr=%q", got.code, requests.Load(), got.stderr)
		}
		assertImageGenerationFiles(t, filepath.Join(home, "Downloads", "gpt-images"), got.stdout, 1, payload)
		assertNativeShellImagePreference(t, home, true)
	})
}

func runNativeShell(t *testing.T, shell nativeShell, work, home, baseURL, script string) mainDispatchResult {
	t.Helper()
	if shell.name == "powershell" || shell.name == "pwsh" {
		script += "; exit $LASTEXITCODE"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	args := append(slices.Clone(shell.args), script)
	if shell.name == "cmd" {
		// cmd.exe does not follow Go's normal Windows argument unquoting.
		// A batch file keeps quotes in the shell script intact.
		const file = "native-shell.cmd"
		if err := os.WriteFile(filepath.Join(work, file), []byte("@echo off\r\n"+script+"\r\nexit /b %errorlevel%\r\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(slices.Clone(shell.args), file)
	}
	child := exec.CommandContext(ctx, shell.executable, args...)
	child.Dir = work
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "OPENAI_") || slices.Contains([]string{"HOME", "USERPROFILE", "APPDATA", "XDG_CONFIG_HOME", "ZDOTDIR", "BASH_ENV", "ENV", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "PAGER", "TERM", "NO_COLOR"}, name) {
			continue
		}
		child.Env = append(child.Env, entry)
	}
	child.Env = append(child.Env, "HOME="+home, "USERPROFILE="+home, "ZDOTDIR="+home,
		"APPDATA="+home, "XDG_CONFIG_HOME="+home,
		"OPENAI_BASE_URL="+baseURL, "NO_COLOR=1", "TERM=dumb", "PAGER=cat")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	err := child.Run()
	if ctx.Err() != nil {
		t.Fatalf("%s timed out: %v", shell.name, ctx.Err())
	}
	code := 0
	if exit, ok := err.(*exec.ExitError); ok {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return mainDispatchResult{code, stdout.String(), stderr.String()}
}

func assertNativeShellImagePreference(t *testing.T, home string, inline bool) {
	t.Helper()
	config := home
	if runtime.GOOS == "darwin" {
		config = filepath.Join(home, "Library", "Application Support")
	}
	data, err := os.ReadFile(filepath.Join(config, "openai", "image-preferences.json"))
	if err != nil {
		t.Fatal(err)
	}
	var prefs struct {
		Version int
		Inline  *bool
	}
	if err := json.Unmarshal(data, &prefs); err != nil || prefs.Version != 1 || prefs.Inline == nil || *prefs.Inline != inline {
		t.Fatalf("saved preference = %s, want version 1 with inline %t (decode error: %v)", data, inline, err)
	}
}
