package main

import (
	"bytes"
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

func TestMainImageHistoryRecipeRequiresReusableEditInputs(t *testing.T) {
	source, payload := imageUploadSource(t)
	for _, tc := range []struct {
		name, image, guide, stdin string
		explicitGuide             bool
	}{
		{"piped mask", source, "mask", "", false}, {"piped markup", source, "markup", "", false},
		{"stdin image", "/dev/stdin", "", string(payload), false}, {"fd image", "/dev/fd/0", "", string(payload), false},
		{"local mask", source, "mask", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Contains(t, r.Header.Get("Content-Type"), "multipart/form-data")
				require.True(t, bytes.Contains(body, payload), "image bytes missing on wire")
				if tc.guide != "" {
					require.Contains(t, string(body), `name="`+tc.guide+`"`)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, imageGenerationResponse(payload))
			}))
			defer server.Close()
			home := t.TempDir()
			input := tc.stdin
			args := []string{"images", "edit", "--image", tc.image, "--prompt", "Test attachment"}
			if tc.explicitGuide {
				args = append(args, "--"+tc.guide, source)
			} else if tc.guide != "" {
				encoded, err := json.Marshal(map[string]string{tc.guide: source})
				require.NoError(t, err)
				input = string(encoded)
			}
			edit := runImageGeneration(t, server, home, input, args...)
			require.Zero(t, edit.code, edit.stderr)
			record := runImageGeneration(t, server, home, "", "images", "history", "show", "latest")
			require.Zero(t, record.code, record.stderr)
			var saved struct {
				Incomplete bool `json:"incomplete_recipe"`
				Request    map[string]json.RawMessage
			}
			require.NoError(t, json.Unmarshal([]byte(record.stdout), &saved))
			recipe := runImageGeneration(t, server, home, "", "images", "history", "recipe", "latest", "--language", "curl")
			if tc.explicitGuide {
				require.False(t, saved.Incomplete)
				require.Contains(t, saved.Request, tc.guide)
				require.Zero(t, recipe.code, recipe.stderr)
				require.Contains(t, recipe.stdout, "mask=@")
				return
			}
			require.True(t, saved.Incomplete)
			if tc.guide != "" {
				require.NotContains(t, saved.Request, tc.guide)
			} else {
				require.NotContains(t, saved.Request, "image")
			}
			require.NotZero(t, recipe.code)
			require.Empty(t, recipe.stdout)
			require.Contains(t, recipe.stderr, "Some inputs were private or supplied on stdin")
		})
	}
}
