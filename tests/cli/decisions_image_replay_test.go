package cli_test

import (
	"context"
	"encoding/base64"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDecisionsImageReplaySnippet(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires POSIX shells and hard-link permissions")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is unavailable")
	}
	doc, err := os.ReadFile("../../docs/decisions-playground.md")
	require.NoError(t, err)
	const start = "```sh\npython3 - request.json image.png request-with-image.json <<'PY'\n"
	_, rest, found := strings.Cut(strings.ReplaceAll(string(doc), "\r\n", "\n"), start)
	require.True(t, found, "documented image helper changed")
	body, _, found := strings.Cut(rest, "\n```\n")
	require.True(t, found, "image helper must have a closing fence")
	script := strings.TrimPrefix(start, "```sh\n") + body + "\n"
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+nmN0AAAAASUVORK5CYII=")
	require.NoError(t, err)
	const request = `{"model":"synthetic","input":[{"role":"user","content":[{"type":"input_text","text":"@literal"},{"type":"input_image","image_url":"data:image/png;base64,..."}]}]}`
	const two = `{"input":[{"content":[{"type":"input_image","image_url":"data:image/png;base64,..."},{"type":"input_image","image_url":"data:image/png;base64,..."}]}]}`
	cases := []struct {
		name, request     string
		image             []byte
		existing, success bool
	}{
		{"success", request, png, false, true},
		{"precise number", strings.Replace(request, `"model":"synthetic"`, `"model":"synthetic","temperature":0.12345678901234567890123`, 1), png, false, true},
		{"format preservation", "\r\n " + strings.Replace(request, "@literal", "café \\u2603", 1) + "\r\n", png, false, true},
		{"escaped placeholder", strings.Replace(request, `data:image/png;base64,...`, `data:image\/png;base64,...`, 1), png, false, false},
		{"other literal placeholder", strings.Replace(request, `"@literal"`, `"data:image/png;base64,..."`, 1), png, false, false},
		{"wrong literal location", strings.Replace(strings.Replace(request, `"@literal"`, `"data:image/png;base64,..."`, 1), `"image_url":"data:image/png;base64,..."`, `"image_url":"data:image\/png;base64,..."`, 1), png, false, false},
		{"nested escaped duplicate", strings.Replace(request, `"type":"input_image"`, `"type":"input_image","\u0074ype":"SYNTHETIC_PRIVATE"`, 1), png, false, false},

		{"existing destination", request, png, true, false},
		{"invalid PNG", request, []byte("not a PNG"), false, false},
		{"missing placeholder", strings.Replace(request, "data:image/png;base64,...", "data:image/png;base64,AAAA", 1), png, false, false},
		{"multiple placeholders", two, png, false, false},
		{"malformed request", "{", png, false, false},
		{"duplicate model", strings.Replace(request, `"model":"synthetic"`, `"model":"SYNTHETIC_PRIVATE","model":"synthetic"`, 1), png, false, false},
		{"non-finite value", strings.Replace(request, `"model":"synthetic"`, `"model":"synthetic","temperature":NaN`, 1), png, false, false},
	}
	for _, shellName := range []string{"bash", "zsh"} {
		t.Run(shellName, func(t *testing.T) {
			shell, err := exec.LookPath(shellName)
			if err != nil {
				t.Skip(shellName + " is unavailable")
			}
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					dir := filepath.Join(t.TempDir(), "working directory")
					require.NoError(t, os.Mkdir(dir, 0700))
					input := filepath.Join(dir, "request.json")
					image := filepath.Join(dir, "image.png")
					output := filepath.Join(dir, "request-with-image.json")
					require.NoError(t, os.WriteFile(input, []byte(tc.request), 0600))
					require.NoError(t, os.WriteFile(image, tc.image, 0600))
					if tc.existing {
						require.NoError(t, os.WriteFile(output, []byte("SYNTHETIC_PRIVATE"), 0600))
					}
					home := t.TempDir()
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					cmd := exec.CommandContext(ctx, shell, "-c", script)
					cmd.Dir = dir
					cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=" + filepath.Dir(python) + ":/usr/bin:/bin"}
					diagnostic, runErr := cmd.CombinedOutput()
					require.NoError(t, ctx.Err(), "helper timed out")
					require.NotContains(t, string(diagnostic), "SYNTHETIC_PRIVATE")
					if tc.success {
						require.NoError(t, runErr, "helper: %s", diagnostic)
						got, err := os.ReadFile(output)
						require.NoError(t, err)
						want := strings.Replace(tc.request, "data:image/png;base64,...", "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png), 1)
						require.JSONEq(t, want, string(got))
						require.Equal(t, want, string(got), "only the placeholder bytes should change")
						if tc.name == "precise number" {
							require.Contains(t, string(got), "0.12345678901234567890123")
						}
						info, err := os.Stat(output)
						require.NoError(t, err)
						require.Equal(t, os.FileMode(0600), info.Mode().Perm())
					} else {
						require.Error(t, runErr, "invalid input must not succeed")
						if tc.existing {
							got, err := os.ReadFile(output)
							require.NoError(t, err)
							require.Equal(t, "SYNTHETIC_PRIVATE", string(got))
						} else {
							_, err := os.Lstat(output)
							require.True(t, os.IsNotExist(err), "unexpected output: %v", err)
						}
					}
					gotInput, err := os.ReadFile(input)
					require.NoError(t, err)
					require.Equal(t, tc.request, string(gotInput))
					gotImage, err := os.ReadFile(image)
					require.NoError(t, err)
					require.Equal(t, tc.image, gotImage)
					entries, err := os.ReadDir(dir)
					require.NoError(t, err)
					names := make([]string, 0, len(entries))
					for _, entry := range entries {
						names = append(names, entry.Name())
					}
					wantNames := []string{"request.json", "image.png"}
					if tc.success || tc.existing {
						wantNames = append(wantNames, "request-with-image.json")
					}
					require.ElementsMatch(t, wantNames, names)
				})
			}
		})
	}
}
