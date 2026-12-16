//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDestructiveConfirmationTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal test")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	for _, test := range []struct {
		name, answer, command, prompt, response, result string
		status, requests, exit                          int
	}{
		{"cancel webhook deletion", "\n", "admin:organization:webhooks delete whe_demo", "Delete organization webhook endpoint whe_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"confirm webhook deletion", "y\n", "admin:organization:webhooks delete whe_demo", "Delete organization webhook endpoint whe_demo?", `{"object":"webhook_endpoint.deleted","id":"whe_demo","deleted":true}`, "Deleted organization webhook endpoint whe_demo.", 200, 1, 0},
		{"cancel webhook rotation", "n\n", "admin:organization:webhooks rotate-secret whe_demo", "Rotate signing secret for organization webhook endpoint whe_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"confirm webhook rotation", "y\n", "admin:organization:webhooks rotate-secret whe_demo", "Rotate signing secret for organization webhook endpoint whe_demo?", `{"object":"webhook_endpoint","id":"whe_demo","signing_secret":"whsec_synthetic"}`, "whsec_synthetic", 200, 1, 0},
		{"archive", "\n", "projects archive proj_demo", "Archive project proj_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"remove member", "\n", "projects users delete proj_demo user_demo", "Remove user user_demo from project proj_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"default", "\n", "skills delete skill_demo", "Delete skill skill_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"no", "n\n", "skills delete skill_demo", "Delete skill skill_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"EOF", "\x04", "skills delete skill_demo", "Delete skill skill_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 0},
		{"interrupt", "\x03", "skills delete skill_demo", "Delete skill skill_demo?", "", "Canceled. Nothing was deleted.", 200, 0, 130},
		{"yes", "y\n", "skills delete skill_demo", "Delete skill skill_demo?", `{"id":"skill_demo","deleted":true,"object":"skill.deleted"}`, "Deleted skill skill_demo.", 200, 1, 0},
		{"container receipt", "y\n", "containers files delete --container-id cntr_demo --file-id cfile_demo", "Delete file cfile_demo in container cntr_demo?", `{"id":"cfile_demo","object":"container.file.deleted","deleted":true}`, "The API returned HTTP 200 for delete file cfile_demo in container cntr_demo, but the CLI did not inspect the response body. Check the target before retrying.", 200, 1, 0},
		{"container contradictory", "y\n", "containers files delete --container-id cntr_demo --file-id cfile_demo", "Delete file cfile_demo in container cntr_demo?", `{"id":"other","object":"container.file.deleted","deleted":false}`, "The API returned HTTP 200 for delete file cfile_demo in container cntr_demo, but the CLI did not inspect the response body. Check the target before retrying.", 200, 1, 0},
		{"container empty", "y\n", "containers files delete --container-id cntr_demo --file-id cfile_demo", "Delete file cfile_demo in container cntr_demo?", "", "Deleted file cfile_demo in container cntr_demo.", 200, 1, 0},
		{"container no content", "y\n", "containers files delete --container-id cntr_demo --file-id cfile_demo", "Delete file cfile_demo in container cntr_demo?", "", "Deleted file cfile_demo in container cntr_demo.", 204, 1, 0},
		{"container accepted", "y\n", "containers files delete --container-id cntr_demo --file-id cfile_demo", "Delete file cfile_demo in container cntr_demo?", `{"id":"cfile_demo"}`, "Request accepted to delete file cfile_demo in container cntr_demo.", 202, 1, 0},

		{"nested", "YES\n", "vector-stores files delete --vector-store-id vs_test --file-id file_demo", "Remove file file_demo from vector store vs_test?", `{"id":"file_demo","deleted":true,"object":"vector_store.file.deleted"}`, "Removed file file_demo from vector store vs_test.", 200, 1, 0},
		{"wrong vector store", "y\n", "vector-stores file-batches cancel vs_test batch_demo", "Cancel file batch batch_demo in vector store vs_test?", `{"id":"batch_demo","object":"vector_store.files_batch","vector_store_id":"vs_other","status":"in_progress"}`, "The API did not confirm the request to cancel file batch batch_demo in vector store vs_test.", 200, 1, 0},
		{"queued", "y\n", "skills delete skill_demo", "Delete skill skill_demo?", `{"id":"skill_demo","deleted":true}`, "Request accepted to delete skill skill_demo.", 202, 1, 0},
		{"failure", "y\n", "skills delete skill_demo", "Delete skill skill_demo?", `{"error":{"message":"Unavailable."}}`, "503", 503, 1, 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				expectedMethod := http.MethodDelete
				if strings.Contains(test.command, " cancel ") || strings.Contains(test.command, " rotate-secret ") {
					expectedMethod = http.MethodPost
				}
				assert.Equal(t, expectedMethod, r.Method)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				fmt.Fprint(w, test.response)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			args := append([]string{"testdata/destructive_confirmation.py", binary, test.answer}, strings.Fields(test.command)...)
			process := exec.CommandContext(ctx, python, args...)
			process.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "TERM=xterm", "NO_COLOR=1",
				"OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=sk-fake-test", "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1"}
			process.Env = append(process.Env, "OPENAI_ADMIN_KEY=synthetic-admin")
			output, err := process.CombinedOutput()
			require.NoError(t, err, "%s", output)
			var result struct {
				Exit       int
				Transcript string
			}
			require.NoError(t, json.Unmarshal(output, &result))
			require.Contains(t, result.Transcript, test.prompt+" [y/N]")
			require.Contains(t, result.Transcript, test.result)
			require.Equal(t, test.exit, result.Exit)
			require.EqualValues(t, test.requests, count.Load())
			if test.name == "container receipt" || test.name == "container contradictory" {
				require.NotContains(t, result.Transcript, "Deleted file cfile_demo in container cntr_demo.")
				require.NotContains(t, result.Transcript, test.response)
			}
			if test.status != 200 {
				require.NotContains(t, result.Transcript, "Deleted skill skill_demo.")
			}
		})
	}
}

func TestDestructiveVoidStreamingResponse(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal test")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	for _, ci := range []bool{false, true} {
		t.Run(fmt.Sprintf("ci=%t", ci), func(t *testing.T) {
			var requests atomic.Int32
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				assert.Equal(t, http.MethodDelete, r.Method)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				fmt.Fprint(w, "private-stream-body")
				w.(http.Flusher).Flush()
				<-release
			}))
			defer server.Close()
			defer close(release)
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			args := append([]string{"testdata/destructive_confirmation.py", binary, "y\n"}, strings.Fields("containers files delete --container-id cntr_demo --file-id cfile_demo")...)
			process := exec.CommandContext(ctx, python, args...)
			process.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + t.TempDir(), "TERM=xterm", "NO_COLOR=1", "OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=sk-fake-test", "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1"}
			if ci {
				process.Env = append(process.Env, "CI=1")
			}
			output, err := process.CombinedOutput()
			require.NoError(t, err, "%s", output)
			var result struct {
				Exit       int
				Transcript string
			}
			require.NoError(t, json.Unmarshal(output, &result), "%s", output)
			assert.Equal(t, 0, result.Exit)
			assert.EqualValues(t, 1, requests.Load())
			if ci {
				assert.Empty(t, result.Transcript)
			} else {
				assert.Contains(t, result.Transcript, "CLI did not inspect the response body")
				assert.NotContains(t, result.Transcript, "Deleted file cfile_demo")
			}
			assert.NotContains(t, result.Transcript, "private-stream-body")
		})
	}
}
