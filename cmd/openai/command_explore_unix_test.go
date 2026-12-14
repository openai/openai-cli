//go:build !windows

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMainExploreStandaloneSelection(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal test")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("Explore selection made an unexpected %s request", r.Method)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(server.Close)

	for _, tc := range []struct{ name, input, key, want string }{
		{"catalog", "", "enter", "openai admin GROUP | COMMAND"},
		{"workflow", "\t", "enter", "openai org costs report --period last-month"},
		{"back to catalog", "\t\t", "enter", "openai admin GROUP | COMMAND"},
		{"preview", "invite a teammate", "enter", "Invite a teammate · Offline preview"},
		{"list", "skills list", "enter", "openai skills list [FLAGS]"},
		{"required input", "files delete", "enter", "Required request inputs: --file-id"},
		{"file permissions", "files permissions", "enter", "Uploads require Files Write."},
		{"upload example", "files JSONL", "enter", "openai files upload [PATH"},
		{"cancel", "skills list", "escape", "Command selection canceled."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, python, "-I", "-B", "testdata/explore_selection.py", binary, tc.input, tc.key)
			child.Env = []string{
				"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "TERM=xterm-256color", "NO_COLOR=1",
				"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_CLI_NO_AUTO_UPDATE=1",
				"OPENAI_API_KEY=sk-test", "OPENAI_BASE_URL=" + server.URL + "/v1",
			}
			output, err := child.CombinedOutput()
			require.NoError(t, err, "%s", output)
			require.Contains(t, string(output), tc.want)
			require.NotContains(t, string(output), "@completion")
		})
	}
}
