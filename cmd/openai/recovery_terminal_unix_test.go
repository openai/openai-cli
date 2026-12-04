//go:build !windows

package main

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainTerminalErrorRecovery(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("terminal checks require Python")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("terminal checks require Bash")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /models":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":{"message":"synthetic-private-detail"}}`))
		case "GET /models/test":
			w.Header().Set("x-should-retry", "false")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"organization_spend_limit_exceeded"}}`))
		default:
			t.Errorf("unexpected API request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	for _, topic := range [][]string{{}, {"setup"}} {
		args := append([]string{"openai", "help"}, topic...)
		t.Run("copy options help/"+strings.Join(args, " "), func(t *testing.T) {
			got := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, append(args, "--xyz"))
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			run, found := strings.CutPrefix(got.stderr, "Unknown option. Run '")
			require.True(t, found)
			run, found = strings.CutSuffix(run, "' to see available options.\n")
			require.True(t, found)
			require.Equal(t, strings.Join(args, " "), run)
			help := runMainDispatch(t, "bash", strings.Fields(run)...)
			require.Equal(t, 0, help.code)
			require.NotEmpty(t, help.stdout)
		})
	}
	for _, tc := range []struct {
		name    string
		args    []string
		code    int
		guide   string
		message string
	}{
		{"typo", []string{"model", "list"}, 3, "", "Unknown command. Try 'models list'."},
		{"unknown child", []string{"models", "xyz"}, 3, "", "Unknown command. Run 'openai help models' to see available commands."},
		{"help typo", []string{"help", "modles"}, 3, "", "Unknown help topic. Try 'openai help models'."},
		{"option typo", []string{"models", "list", "--max-itmes", "2"}, 1, "", "Unknown option. Try --max-items instead."},
		{"unknown option", []string{"models", "list", "--synthetic-private-flag"}, 1, "", "Unknown option. Run 'openai help models list' to see available options."},
		{"invalid integer", []string{"models", "list", "--max-items", "synthetic-private-value"}, 1, "", "Invalid value for --max-items. Expected an integer, such as 1."},
		{"file error", []string{"files", "upload", "synthetic-private-missing", "--purpose", "user_data"}, 1, "", "File not found. Check the path for --file."},
		{"permission error", []string{"models", "list"}, 1, "openai help permissions", ""},
		{"spend limit", []string{"models", "retrieve", "--model", "test"}, 1, "openai help admin organization spend-limit retrieve", ""},
		{"existing setup guide", []string{"auth", "login"}, 3, "", "This CLI uses an API key. Run 'openai help setup' for setup instructions."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, noColor := range []string{"", "1"} {
				env := map[string]string{"COLORFGBG": "15;0", "COLORTERM": "truecolor", "NO_COLOR": noColor, "FORCE_COLOR": ""}
				got := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, append([]string{"openai"}, tc.args...), env)
				require.Equal(t, tc.code, got.code)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "synthetic-private")
				require.NotContains(t, got.stderr, "\x1b")
				if tc.guide != "" {
					require.Equal(t, 1, strings.Count(got.stderr, tc.guide))
				} else {
					require.Equal(t, tc.message+"\n", got.stderr)
				}
			}
		})
	}
}
