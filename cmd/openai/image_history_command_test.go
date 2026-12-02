package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageHistoryLatestUsesCurrentProject(t *testing.T) {
	png := imageGenerationPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	home := t.TempDir()
	run := func(project string, args ...string) mainDispatchResult {
		return runImageGeneration(t, server, home, "", append([]string{"--project", project}, args...)...)
	}
	for _, item := range []struct{ project, prompt string }{
		{"one", "First result"}, {"one", "Second result"}, {"two", "Another project"},
	} {
		got := run(item.project, "images", "generate", "--prompt", item.prompt)
		require.Zero(t, got.code, got.stderr)
	}
	for _, project := range []string{"one", "two"} {
		var rows []struct {
			ID    string
			Files []struct{ Path string }
		}
		list := run(project, "--format", "json", "images", "history")
		require.Zero(t, list.code, list.stderr)
		require.NoError(t, json.Unmarshal([]byte(list.stdout), &rows))
		require.NotEmpty(t, rows)
		require.Len(t, rows[0].ID, 32)
		require.Len(t, rows[0].Files, 1)
		for _, selector := range []string{"latest", rows[0].ID} {
			path := run(project, "images", "history", "path", selector)
			require.Zero(t, path.code, path.stderr)
			require.Equal(t, rows[0].Files[0].Path+"\n", path.stdout)
		}
		text := run(project, "images", "history")
		require.Zero(t, text.code, text.stderr)
		require.True(t, strings.HasPrefix(text.stdout, rows[0].ID+"  "))
		require.NotContains(t, text.stdout, "path latest")
	}
	empty := run("empty", "images", "history", "path", "latest")
	require.NotZero(t, empty.code)
	require.Contains(t, empty.stderr, "No saved image history for this project")
}
