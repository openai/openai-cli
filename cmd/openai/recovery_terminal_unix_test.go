//go:build !windows

package main

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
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
	for _, tc := range []struct {
		name       string
		args       []string
		code       int
		next       string
		correction string
	}{
		{"typo", []string{"modles", "list"}, 3, "openai help models list", "'models list'"},
		{"unknown child", []string{"files", "zzzzz"}, 3, "openai help files", ""},
		{"help typo", []string{"help", "modles"}, 3, "openai help models", ""},
		{"option typo", []string{"models", "list", "--max-itmes", "2"}, 1, "openai models list --help", "--max-items"},
		{"file error", []string{"files", "upload", "synthetic-private-missing", "--purpose", "user_data"}, 1, "openai help files upload", ""},
		{"permission error", []string{"models", "list"}, 1, "openai help permissions", ""},
		{"spend limit", []string{"models", "retrieve", "--model", "test"}, 1, "openai help admin organization spend-limit retrieve", ""},
		{"existing setup guide", []string{"auth", "login"}, 3, "openai help setup", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"COLORFGBG": "15;0", "COLORTERM": "truecolor", "NO_COLOR": "", "FORCE_COLOR": ""}
			for _, plain := range []bool{false, true} {
				if plain {
					env["NO_COLOR"] = "1"
				}
				got := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, append([]string{"openai"}, tc.args...), env)
				require.Equal(t, tc.code, got.code)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "synthetic-private")
				require.Equal(t, 1, strings.Count(ansi.Strip(got.stderr), tc.next))
				if plain {
					require.Equal(t, ansi.Strip(got.stderr), got.stderr)
					continue
				}
				const blue = "\x1b[38;2;138;168;255m"
				require.Contains(t, got.stderr, blue+tc.next)
				if tc.correction != "" {
					require.Contains(t, got.stderr, blue+tc.correction)
				}
			}
		})
	}
}
