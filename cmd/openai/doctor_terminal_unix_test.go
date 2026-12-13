//go:build !windows

package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestMainDoctorTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Doctor terminal tests require Python 3")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Doctor terminal tests require Bash")
	}
	for _, width := range []int{40, 80} {
		for _, command := range []string{"openai doctor --help", "openai doctor"} {
			t.Run(fmt.Sprintf("%d/%s", width, command), func(t *testing.T) {
				run := func(noColor string) string {
					t.Helper()
					env := map[string]string{
						"COLORFGBG": "15;0", "COLORTERM": "truecolor", "NO_COLOR": noColor, "FORCE_COLOR": "",
						"OPENAI_API_KEY": "", "OPENAI_CLI_NO_UPDATE_CHECK": "1", "OPENAI_CLI_NO_AUTO_UPDATE": "1",
					}
					// macOS stty warns when the harness uses separate PTYs for stdout and stderr.
					script := fmt.Sprintf("stty cols %d <&1 2>/dev/null && %s", width, command)
					got := runFilesReceiptPTYCommand(t, python, bash, t.TempDir(), "https://synthetic.invalid", script, nil, env)
					require.Zero(t, got.code, "%s", got.stderr)
					require.Empty(t, got.stderr)
					require.NotContains(t, got.stdout, "synthetic.invalid")
					return got.stdout
				}
				plain, color := run("1"), run("")
				require.NotContains(t, plain, "\x1b")
				require.Contains(t, color, "\x1b[")
				require.Equal(t, plain, ansi.Strip(color))
				for line := range strings.SplitSeq(plain, "\n") {
					require.LessOrEqual(t, ansi.StringWidth(line), width, "%q", line)
				}
				if command == "openai doctor --help" {
					require.Contains(t, plain, "$ openai doctor --format json\n")
					require.Contains(t, plain, "openai help --all doctor\n")
				} else {
					require.Contains(t, plain, "Local doctor  offline")
					require.Contains(t, plain, "openai help setup\n")
				}
			})
		}
	}
}

func TestMainDoctorOnlineTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Doctor terminal tests require Python 3")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Doctor terminal tests require Bash")
	}
	server, requests := globalFlagsServer(t, `{"error":{"message":"synthetic-private"}}`, 403)
	for _, width := range []int{40, 80} {
		script := fmt.Sprintf("stty cols %d <&1 2>/dev/null && openai doctor --online --debug", width)
		got := runFilesReceiptPTYCommand(t, python, bash, t.TempDir(), server.URL, script, nil, map[string]string{
			"NO_COLOR": "1", "OPENAI_API_KEY": doctorTransportKey, "OPENAI_PROJECT_ID": "synthetic-private",
			"OPENAI_CUSTOM_HEADERS": "OpenAI-Project: synthetic-overridden", "GOPROXY": "off",
		})
		require.Equal(t, 1, got.code, got.stderr)
		assertAuthStatusPrivate(t, got, "synthetic", server.URL)
		require.Equal(t, "/models", globalFlagsOneRequest(t, requests).path)
		for line := range strings.SplitSeq(got.stdout, "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), width, line)
		}
		words := strings.Join(strings.Fields(got.stdout), " ")
		for _, want := range []string{"GET /models (HTTP 403)", "Model listing denied", "Check model read access", "OPENAI_PROJECT_ID overrides OPENAI_CUSTOM_HEADERS"} {
			require.Contains(t, words, want)
		}
	}
}
