package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"
)

func TestMainDispatchYAMLListDocuments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("after") {
		case "":
			io.WriteString(w, resourceFilePage([]string{"file_a", "file_b"}, true))
		case "file_b":
			io.WriteString(w, resourceFilePage([]string{"file_c"}, false))
		default:
			t.Error("unexpected file cursor")
			http.Error(w, "bad cursor", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	run := func(flags ...string) string {
		t.Helper()
		got := runReadableCommand(t, server, append([]string{"files", "list", "--format", "YaMl"}, flags...)...)
		require.Zero(t, got.code, got.stderr)
		require.Empty(t, got.stderr)
		return got.stdout
	}
	decoder := yaml.NewDecoder(strings.NewReader(run()))
	for _, id := range []string{"file_a", "file_b", "file_c"} {
		var file map[string]any
		require.NoError(t, decoder.Decode(&file))
		require.Equal(t, id, file["id"])
		require.Equal(t, "synthetic.txt", file["filename"])
	}
	var extra any
	require.ErrorIs(t, decoder.Decode(&extra), io.EOF)

	require.Empty(t, run("--max-items", "0"))
	require.Equal(t, "file_a\n", run("--transform", "id", "--max-items", "1"))
	require.Equal(t, "file_a\n---\nfile_b\n", run("--transform", "id", "--max-items", "2"))
	require.Equal(t, "file_a\nfile_b\nfile_c\n", run("--transform", "id", "--raw-output"))
}
