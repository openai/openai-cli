//go:build !windows

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func TestMainReadableResponseAnswerTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the response PTY test")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for the response PTY test")
	}
	const response = `{"id":"resp_fixture","object":"response","status":"completed","model":"fixture-model","output":[{"type":"reasoning","summary":[]},{"type":"message","role":"assistant","content":[{"type":"output_text","text":"First line\nSecond line"}]}],"created_at":1781135168.125}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost || req.URL.Path != "/responses" {
			t.Errorf("unexpected request: %s %s", req.Method, req.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, response)
	}))
	t.Cleanup(server.Close)
	const wantDate = "Created at: 2026-06-10T23:46:08.125Z\n"
	const want = "First line\nSecond line\n\nModel: fixture-model\nResponse ID: resp_fixture\n\nDetails\n" + wantDate
	for _, tc := range []struct {
		name, background, noColor, ci, color string
		flags                                []string
		compact                              bool
	}{
		{name: "dark", background: "15;0", color: "\x1b[38;2;138;168;255m", compact: true},
		{name: "light", background: "0;15", color: "\x1b[38;2;49;89;188m", compact: true},
		{name: "unknown background", color: "\x1b[1m", compact: true},
		{name: "NO_COLOR", background: "15;0", noColor: "1", compact: true},
		{name: "explicit text", flags: []string{"--format", "text"}},
		{name: "CI", ci: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"COLORFGBG": tc.background, "COLORTERM": "truecolor", "NO_COLOR": tc.noColor,
				"FORCE_COLOR": "", "CI": tc.ci, "OPENAI_CLI_NO_AUTO_UPDATE": "1", "OPENAI_CLI_NO_UPDATE_CHECK": "1", "TZ": "UTC", "LC_ALL": "C"}
			args := append([]string{"openai", "responses", "create", "--input", "test", "--model", "fixture-model"}, tc.flags...)
			got := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, env)
			require.Zero(t, got.code, "%+v", got)
			if !tc.compact {
				require.Contains(t, got.stdout, "Output:\n")
				require.Contains(t, got.stdout, wantDate)
				require.NotContains(t, got.stdout, "Response ID:")
				require.Empty(t, got.stderr)
				return
			}
			require.Equal(t, want, ansi.Strip(got.stdout))
			if tc.color == "" {
				require.Equal(t, want, got.stdout)
			} else {
				require.Contains(t, got.stdout, tc.color+"Model:")
				require.Contains(t, got.stdout, tc.color+"Response ID:")
			}
			require.Equal(t, "Full data: --format json.\n", got.stderr)
		})
	}
}
