package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainUploadRejectsInvalidBinaryPaths(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()

	for _, tc := range []struct {
		name, field, input string
		args               []string
	}{
		{"empty flag", "file", "", []string{"files", "upload", "--file", "", "--purpose", "batch"}},
		{"empty legacy flag", "file", "", []string{"files", "create", "--file=", "--purpose", "user_data"}},
		{"empty part", "data", "", []string{"uploads", "parts", "create", "upload-test", "--data", ""}},
		{"empty piped path", "file", `{"file":"","purpose":"batch"}`, []string{"files", "upload"}},
		{"null path", "file", "file: null\npurpose: batch", []string{"files", "create"}},
		{"nested path", "file", `{"file":{"path":"@missing-private-path"},"purpose":"batch"}`, []string{"files", "upload"}},
		{"multiple paths", "data", "data: [missing-private-path]", []string{"uploads", "parts", "create", "upload-test"}},
		{"numeric path", "data", `{"data":123}`, []string{"uploads:parts", "create", "--upload-id", "upload-test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.input)), nil, tc.args...)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "--"+tc.field)
			require.Contains(t, got.stderr, "path")
			require.NotContains(t, got.stderr, "missing-private-path")
		})
	}
	require.Zero(t, requests.Load())
}
