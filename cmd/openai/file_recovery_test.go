package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainFileListEmptyContinuationRecovery(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("limit") == "30" {
			fmt.Fprint(w, `{"data":[{"id":"file-one"},{"id":"file-two"}],"has_more":false}`)
			return
		}
		fmt.Fprint(w, `{"data":[],"has_more":true,"last_id":null}`)
	}))
	defer server.Close()

	run := func(args ...string) mainDispatchResult {
		before := requests.Load()
		got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=synthetic"},
			append([]string{"openai", "files", "list", "--purpose", "batch", "--max-items", "1"}, args...)...)
		require.Equal(t, before+1, requests.Load())
		return got
	}
	got := run("--limit", "1")
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "missing or repeated cursor")
	require.Contains(t, got.stderr, "larger --limit")
	require.Contains(t, got.stderr, "--max-items")

	for _, args := range [][]string{nil, {"--limit", "10000"}, {"--limit", "1", "--format", "json"}} {
		got = run(args...)
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, "larger --limit")
	}
	got = run("--limit", "30", "--format", "json")
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, `[{"id":"file-one"}]`, got.stdout)
}

func TestMainFileUploadCompletionUncertain(t *testing.T) {
	const detail = `{"message":"private-server-detail","type":"server_error"}`
	args := []string{"uploads", "complete", "upload-private-id", "--part-id", "part-private-id", "--md5", "private-digest"}
	for _, status := range []int{500, 502, 503, 504, 408} {
		got := runMainCommandAPIErrorResponse(t, status, "application/json", `{"error":`+detail+`}`, args)
		require.Contains(t, got.stderr, "upload may already be complete")
		require.Contains(t, got.stderr, "files list")
		require.Contains(t, got.stderr, fmt.Sprintf("HTTP %d", status))
		require.NotContains(t, got.stderr, "private")
	}
	got := runMainCommandAPIErrorResponse(t, 500, "application/json", `{"error":`+detail+`}`, args, "--format-error", "json")
	require.JSONEq(t, detail, got.stderr)
	got = runMainCommandAPIErrorResponse(t, 500, "application/json", `{"error":`+detail+`}`, []string{"uploads", "cancel", "upload-private-id"})
	require.NotContains(t, got.stderr, "files list")
}

func TestMainFileUploadCompletionPreservesFirstFailure(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					w.Header().Set("retry-after-ms", "1")
					w.WriteHeader(http.StatusInternalServerError)
					fmt.Fprint(w, `{"error":{"message":"first failure","type":"server_error"}}`)
					return
				}
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"already complete","code":"upload_not_pending"}}`)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=synthetic"},
				"openai", "uploads", "complete", "upload-test", "--part-id", "part-test", "--format-error", format)
			require.Equal(t, int32(1), calls.Load())
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			if format == "json" {
				require.JSONEq(t, `{"message":"first failure","type":"server_error"}`, got.stderr)
			} else {
				require.Contains(t, got.stderr, "HTTP 500")
				require.Contains(t, got.stderr, "files list")
			}
		})
	}
}
