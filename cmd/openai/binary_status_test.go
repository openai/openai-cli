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

func TestMainConditionalDownload(t *testing.T) {
	for _, tc := range []struct {
		name     string
		redirect bool
		status   int
		body     string
	}{
		{"not modified", false, http.StatusNotModified, ""},
		{"redirect to not modified", true, http.StatusNotModified, ""},
		{"empty success", false, http.StatusOK, ""},
		{"redirect to content", true, http.StatusOK, "\x00\xffupdated"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const tag = `"existing"`
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Header.Get("If-None-Match") != tag {
					t.Error("missing download validator")
				}
				if tc.redirect && r.URL.Path != "/final" {
					http.Redirect(w, r, "/final", http.StatusTemporaryRedirect)
					return
				}
				if tc.status == http.StatusNotModified {
					w.Header().Set("ETag", tag)
				}
				w.WriteHeader(tc.status)
				if tc.body != "" {
					_, _ = io.WriteString(w, tc.body)
				}
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "copy.bin")
			require.NoError(t, os.WriteFile(path, []byte("original"), 0600))
			got := runShellSaveCommand(t, server, "files", "download", "file_synthetic", "--header", "If-None-Match: "+tag, "--output", path)
			expectedRequests := 1
			if tc.redirect {
				expectedRequests++
			}
			require.EqualValues(t, expectedRequests, requests.Load())
			require.Empty(t, got.stdout)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			if tc.status == http.StatusNotModified {
				require.Equal(t, "original", string(data))
				require.Equal(t, 1, got.code)
				require.Contains(t, got.stderr, "HTTP 304")
				require.NotContains(t, got.stderr, "Wrote output")
			} else {
				require.Zero(t, got.code, got.stderr)
				require.Equal(t, tc.body, string(data))
				require.Equal(t, "Wrote output to: "+path+"\n", got.stderr)
			}
		})
	}
}

func TestMainBinaryDownloadRejectsRedirectBody(t *testing.T) {
	for _, command := range shellBinarySaveCommands() {
		t.Run(strings.Join(command, " "), func(t *testing.T) {
			// A redirect without Location reaches the caller as a final response.
			server, requests := globalFlagsServer(t, "synthetic-private-body", http.StatusFound)
			got := runShellSaveCommand(t, server, append(command, "--output", "-", "--format-error", "json")...)
			globalFlagsOneRequest(t, requests)
			require.Empty(t, got.stdout)
			require.Equal(t, 1, got.code)
			require.Contains(t, decodeMainStructuredError(t, "json", got.stderr)["message"], "HTTP 302")
			require.NotContains(t, got.stderr, "synthetic-private-body")
		})
	}
}

func TestMainDownloadRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Range") != "bytes=1-3" {
			t.Error("missing download range")
		}
		w.Header().Set("Content-Range", "bytes 1-3/5")
		w.WriteHeader(http.StatusPartialContent)
		_, _ = io.WriteString(w, "\x00\xffx")
	}))
	defer server.Close()
	got := runShellSaveCommand(t, server, "files", "content", "file_synthetic", "--header", "Range: bytes=1-3", "--output", "-")
	require.Equal(t, mainDispatchResult{stdout: "\x00\xffx"}, got)
}

func TestMainBatchFileRejectsMissingRepresentation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/batches/batch_synthetic" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, batchesWorkflowResponse("completed", batchesWorkflowCounts))
			return
		}
		w.WriteHeader(http.StatusNotModified)
	}))
	defer server.Close()
	dir := t.TempDir()
	for _, args := range [][]string{
		{"download", "batch_synthetic", "--output", filepath.Join(dir, "out.jsonl")},
		{"results", "batch_synthetic", "--format", "jsonl"},
		{"wait", "batch_synthetic", "--output-dir", dir},
	} {
		t.Run(args[0], func(t *testing.T) {
			got := runShellSaveCommand(t, server, append([]string{"batches"}, args...)...)
			require.NotZero(t, got.code)
			require.Contains(t, got.stderr, "HTTP 304")
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}
