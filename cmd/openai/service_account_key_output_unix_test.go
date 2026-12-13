//go:build !windows

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMainServiceAccountKeyTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY test")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for the Unix PTY test")
	}
	for _, tc := range []struct {
		name, response string
		args           []string
		code, requests int
		want           string
	}{
		{"account default", serviceAccountFixture, []string{"create", "proj_fixture", "--name", "Synthetic"}, 3, 0, "--secret-output"},
		{"key default", serviceKeyFixture, []string{"api-keys", "create", "proj_fixture", "user_fixture"}, 3, 0, "--secret-output"},
		{"redirect required", serviceKeyFixture, []string{"api-keys", "create", "proj_fixture", "user_fixture", "--secret-output", "stdout", "--format", "json"}, 3, 0, "redirection"},
		{"account text", serviceAccountFixture, []string{"create", "proj_fixture", "--name", "Synthetic", "--format", "text"}, 3, 0, "--secret-output"},
		{"key text", serviceKeyFixture, []string{"api-keys", "create", "proj_fixture", "user_fixture", "--format", "text"}, 3, 0, "--secret-output"},
		{"keyless missing key field", `{"id":"user_fixture","role":"none"}`, []string{"create", "proj_fixture", "--name", "Synthetic", "--create-service-account-only=true"}, 1, 1, "could not confirm"},
		{"keyless missing role", `{"id":"user_fixture","api_key":null}`, []string{"create", "proj_fixture", "--name", "Synthetic", "--create-service-account-only=true"}, 1, 1, "could not confirm"},
		{"keyless unexpected role", `{"id":"user_fixture","role":"member","api_key":null}`, []string{"create", "proj_fixture", "--name", "Synthetic", "--create-service-account-only=true"}, 1, 1, "could not confirm"},
		{"keyless", `{"id":"user_fixture","role":"none","api_key":null}`, []string{"create", "proj_fixture", "--name", "Synthetic", "--create-service-account-only=true"}, 0, 1, "user_fixture"},
		{"unexpected key", serviceAccountFixture, []string{"create", "proj_fixture", "--name", "Synthetic", "--create-service-account-only=true"}, 1, 1, "unexpectedly returned"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, tc.response)
			args := append([]string{"openai", "projects", "service-accounts"}, tc.args...)
			result := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, map[string]string{"OPENAI_ADMIN_KEY": "synthetic-admin"})
			output := result.stdout + result.stderr
			if result.code != tc.code || len(requests) != tc.requests || strings.Contains(output, "synthetic-service-secret") || !strings.Contains(output, tc.want) {
				t.Fatalf("terminal response: %d calls, %+v", len(requests), result)
			}
		})
	}
}

func TestMainServiceAccountKeylessBlockedReceipt(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY test")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"keyless", "keyless-combined"} {
		t.Run(mode, func(t *testing.T) {
			marker := filepath.Join(t.TempDir(), "response-flushed")
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "POST" || r.URL.Path != "/organization/projects/proj_fixture/service_accounts" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				w.Header().Set("Content-Type", "application/json")
				if _, err := io.WriteString(w, `{"id":"user_fixture","role":"none","api_key":null}`); err != nil {
					t.Error(err)
					return
				}
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Error(err)
					return
				}
				if err := os.WriteFile(marker, []byte("ready"), 0600); err != nil {
					t.Error(err)
				}
			}))
			t.Cleanup(server.Close)
			ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, python, "-c", adminKeyBlockedReceiptPTY, mode, marker, binary,
				"-test.run=^TestMainDispatchProcess$", "--", "openai", "--base-url", server.URL,
				"--format-error", "json", "projects", "service-accounts", "create", "proj_fixture",
				"--name", "Synthetic", "--create-service-account-only=true")
			child.Env = []string{"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_ADMIN_KEY=synthetic-admin"}
			if out, err := child.CombinedOutput(); err != nil {
				t.Fatalf("blocked keyless receipt: %v\n%s", err, out)
			}
			if requests.Load() != 1 {
				t.Fatalf("got %d creation requests", requests.Load())
			}
		})
	}
}
