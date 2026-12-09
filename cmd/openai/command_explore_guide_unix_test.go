//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMainDispatchExploreGuidedInput(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal test")
	}
	work, binary := buildNativeShellCLI(t)
	for _, tc := range []struct {
		action   string
		requests int32
	}{
		{"print", 0}, {"cancel", 0}, {"run", 1}, {"reject", 1},
	} {
		t.Run(tc.action, func(t *testing.T) {
			home := t.TempDir()
			// A guided run must use the current executable even when PATH selects a different CLI.
			require.NoError(t, os.WriteFile(filepath.Join(home, "openai"), []byte("#!/bin/sh\nexit 42\n"), 0700))
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if _, err := os.Stat(filepath.Join(home, "confirmed")); err != nil {
					t.Error("the guide sent a request before explicit confirmation")
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/batches" || r.Header.Get("OpenAI-Project") != "proj_guide" {
					t.Error("guided request changed the operation or project")
				}
				var body map[string]string
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) != 3 ||
					body["input_file_id"] != "file_guide" || body["endpoint"] != "/v1/responses" || body["completion_window"] != "24h" {
					t.Error("the submitted inputs differed from the reviewed command")
				}
				w.Header().Set("Content-Type", "application/json")
				if tc.action == "reject" {
					w.Header().Set("X-Request-ID", "req_guide")
					w.WriteHeader(http.StatusBadRequest)
					io.WriteString(w, `{"error":{"message":"invalid test input","type":"invalid_request_error"}}`)
					return
				}
				io.WriteString(w, `{"id":"batch_guide","object":"batch","status":"validating"}`)
			}))
			t.Cleanup(server.Close)

			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, python, "-I", "-B", "testdata/explore_guide.py", filepath.Join(work, binary), tc.action)
			child.Env = []string{
				"HOME=" + home, "PATH=" + home + ":/usr/bin:/bin", "TERM=xterm-256color", "NO_COLOR=1",
				"OPENAI_CLI_NO_AUTO_UPDATE=1", "OPENAI_CLI_NO_UPDATE_CHECK=1",
				"OPENAI_API_KEY=sk-test", "OPENAI_BASE_URL=" + server.URL + "/v1",
			}
			output, err := child.CombinedOutput()
			require.NoError(t, err, "%s", output)
			require.Equal(t, tc.requests, requests.Load())
		})
	}
}
