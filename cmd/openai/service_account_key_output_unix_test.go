//go:build !windows

package main

import (
	"os/exec"
	"strings"
	"testing"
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
