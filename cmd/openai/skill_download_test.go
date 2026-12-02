package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainSkillDownloadSelectsArchive(t *testing.T) {
	const defaultPath = "/skills/skill_demo/content"
	const versionPath = "/skills/skill_demo/versions/2/content"
	archives := map[string]string{
		defaultPath: "PK\x03\x04\x00\xffdefault",
		versionPath: "PK\x03\x04\x00\xffversion two",
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		archive, ok := archives[r.URL.Path]
		if r.Method != http.MethodGet || !ok || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/zip")
		io.WriteString(w, archive)
	}))
	t.Cleanup(server.Close)

	for _, tc := range []struct {
		name, path, stdin string
		args              []string
	}{
		{"default", defaultPath, "", []string{"skill_demo"}},
		{"version flag", versionPath, "", []string{"skill_demo", "--version", "2"}},
		{"named skill", versionPath, "", []string{"--version", "2", "--skill-id", "skill_demo"}},
		{"piped default", defaultPath, `{"skill_id":"skill_demo"}`, nil},
		{"piped version", versionPath, `{"skill_id":"skill_demo","version":"2"}`, nil},
		{"flag overrides pipe", versionPath, `{"skill_id":"skill_demo","version":"1"}`, []string{"--version", "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input *os.File
			if tc.stdin != "" {
				input = shellFileInput(t, []byte(tc.stdin))
			}
			args := append([]string{"skills", "download", "-o", "-"}, tc.args...)
			got := runShellFileCommand(t, server, input, nil, args...)
			require.Zero(t, got.code, got.stderr)
			require.Equal(t, archives[tc.path], got.stdout)
			require.Empty(t, got.stderr)
		})
	}
}

func TestMainSkillDownloadMissingVersionPreservesFile(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"error":{"message":"Version missing","type":"invalid_request_error"}}`, http.StatusNotFound)
	destination := filepath.Join(t.TempDir(), "keep.zip")
	require.NoError(t, os.WriteFile(destination, []byte("existing archive"), 0600))
	got := runShellFileCommand(t, server, nil, nil, "skills", "download", "skill_demo", "--version", "9", "-o", destination)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "Version missing")
	require.Equal(t, "/skills/skill_demo/versions/9/content", globalFlagsOneRequest(t, requests).path)
	content, err := os.ReadFile(destination)
	require.NoError(t, err)
	require.Equal(t, "existing archive", string(content))
}
