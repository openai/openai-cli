package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainRejectsInvalidJSONResponses(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		args       []string
	}{
		{"empty", "", nil},
		{"spaces", "\t \n", nil},
		{"truncated", `{"id":"private-marker"`, nil},
		{"html", "<body>private-marker</body>", nil},
		{"adjacent objects", `{"id":"private-marker"}{}`, []string{"--transform", "id", "--raw-output"}},
		{"adjacent arrays", `[][]`, nil},
		{"adjacent string", ` "private-marker" 1`, nil},
		{"adjacent literal", "true \nfalse", nil},
		{"trailing garbage", "1 \xff", nil},
		{"invalid UTF-8", "{\"id\":\"private-marker\xff\"}", nil},
		{"non-JSON space", " \x00{\"id\":1}", nil},
		{"post", `{"id":"private-marker","output":[]}trailing`, []string{"responses", "create", "--input", "hi"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			args := append([]string{"--format", "json", "--format-error", "json"}, tc.args...)
			if tc.name != "post" {
				args = append(args, "files", "retrieve", "file_fixture")
			}
			got := runReadableCommand(t, server, args...)
			require.Equal(t, int32(1), requests.Load())
			require.Equal(t, 1, got.code, got.stderr)
			require.Empty(t, got.stdout)
			require.Contains(t, decodeMainStructuredError(t, "json", got.stderr)["message"], "invalid JSON")
			require.NotContains(t, got.stderr, "private-marker")
		})
	}
}

func TestMainValidJSONResponses(t *testing.T) {
	for _, raw := range []string{`{"id":"file_a"}`, `[1,2]`, `"value"`, "12.5", "null", "false"} {
		server, _ := globalFlagsServer(t, " \t\r\n"+raw+"\r \n")
		got := runReadableCommand(t, server, "--format", "json", "files", "retrieve", "file_fixture")
		require.Zero(t, got.code, got.stderr)
		require.JSONEq(t, raw, got.stdout)
	}
}

func TestMainDeepRawJSONResponse(t *testing.T) {
	const depth = 10_001
	body := strings.Repeat("[", depth) + `{"value":1e9999}` + strings.Repeat("]", depth)
	server, _ := globalFlagsServer(t, body)
	args := []string{"files", "retrieve", "file_fixture", "--format", "raw"}
	got := runReadableCommand(t, server, args...)
	require.Zero(t, got.code, got.stderr)
	require.Equal(t, body+"\n", got.stdout)

	bad, _ := globalFlagsServer(t, body+" false")
	got = runReadableCommand(t, bad, args...)
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid JSON")
}

func TestMainInvalidJSONBeforeImageSaving(t *testing.T) {
	body := `{"object":"response","status":"completed","output":[` + responseImageItem("ig_demo", responseImageFixture) + `]}{}`
	server, _ := globalFlagsServer(t, body)
	dir := t.TempDir()
	got := runReadableCommand(t, server, "responses", "retrieve", "resp_fixture", "--image-output-dir", dir)
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid JSON")
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestMainInvalidJSONBeforeSummary(t *testing.T) {
	for _, tc := range []struct {
		name, body, method string
		args               []string
	}{
		{"truncated model", `{"id":"model_synthetic","object":"model","created":17`, "GET", []string{"models", "retrieve", "model_fixture"}},
		{"missing comma", `{"id":"model_synthetic","object":"model" "created":17}`, "GET", []string{"models", "retrieve", "model_fixture"}},
		{"project read", strings.TrimSuffix(projectLifecycleActive, "}"), "GET", []string{"admin", "projects", "retrieve", "proj_requested"}},
		{"project update", strings.TrimSuffix(projectLifecycleActive, "}"), "POST", []string{"admin", "projects", "update", "proj_requested", "--name", "Requested name"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, flags := range [][]string{nil, {"--format", "text", "--transform", "@this"}} {
				server, requests := globalFlagsServer(t, tc.body)
				args := append([]string{"openai"}, flags...)
				got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), append(args, tc.args...)...)
				require.Equal(t, tc.method, globalFlagsOneRequest(t, requests).method)
				require.Equal(t, 1, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "invalid JSON")
				for _, marker := range []string{"proj_returned", "Returned name", "model_synthetic", resourceSummaryHint} {
					require.NotContains(t, got.stderr, marker)
				}
			}
		})
	}
}

func TestMainInvalidJSONBeforeUploadReceipt(t *testing.T) {
	file := filepath.Join(t.TempDir(), "fixture.txt")
	payload := []byte("synthetic upload")
	require.NoError(t, os.WriteFile(file, payload, 0600))
	server, requests := filesWorkflowUploadServerWithResponse(t, filepath.Base(file), payload, http.StatusOK, filesWorkflowMetadata+"{}")
	got := runReadableCommand(t, server, "files", "upload", file, "--purpose", "user_data")
	require.EqualValues(t, 1, requests.Load())
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid JSON")
	require.NotContains(t, got.stderr, filesWorkflowID)
	require.NotContains(t, got.stderr, "Uploaded ")
}

func TestMainCredentialWriteInvalidJSON(t *testing.T) {
	for _, route := range [][]string{
		{"projects", "service-accounts"},
		{"admin:organization:projects:service-accounts"},
	} {
		server, requests := globalFlagsServer(t, `{"id":"sa_demo","api_key":{"value":"private-marker"}} false`)
		args := append([]string{"openai"}, route...)
		args = append(args, "create", "--project-id", "proj_fixture", "--name", "Example", "--format-error", "text")
		got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
		require.Equal(t, http.MethodPost, globalFlagsOneRequest(t, requests).method)
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, "Check the key or service-account inventory")
		require.NotContains(t, got.stderr, "private-marker")
		require.NotContains(t, got.stderr, "Retry this read command")
	}
}
