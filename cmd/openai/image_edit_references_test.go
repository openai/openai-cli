package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageEditReferencesSelectJSON(t *testing.T) {
	_, png := imageUploadSource(t)
	type captured struct {
		Path, Media string
		Body        map[string]any
	}
	requests := make(chan captured, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := captured{Path: r.URL.Path, Media: r.Header.Get("Content-Type")}
		if err := json.NewDecoder(r.Body).Decode(&got.Body); err != nil {
			http.Error(w, "invalid JSON", 400)
			return
		}
		requests <- got
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	for _, tt := range []struct {
		name, input string
		flags       []string
	}{
		{"flags", "", []string{"--reference", `{"image_url":"https://example.test/source.png?style=a%2Bb&view=1"}`, "--reference", `{"file_id":"file-example"}`, "--prompt", "Test edit"}},
		{"short flags", "", []string{"--reference", "https://example.test/source.png?style=a%2Bb&view=1", "--reference", "file-example", "--prompt", "Test edit", "--moderation", "low"}},
		{"mixed flags", "", []string{"--reference", "https://example.test/source.png?style=a%2Bb&view=1", "--reference", `{"file_id":"file-example"}`, "--prompt", "Test edit"}},
		{"piped YAML", "images:\n  - image_url: https://example.test/source.png?style=a%2Bb&view=1\n  - file_id: file-example\nprompt: Test edit\n", nil},
		{"piped", `{"images":[{"image_url":"https://example.test/source.png?style=a%2Bb&view=1"},{"file_id":"file-example"}],"markup":{"file_id":"file-overlay"},"moderation":"low","prompt":"Test edit"}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_UNTRUSTED_STDIN", "true")
			home := t.TempDir()
			result := runImageGeneration(t, server, home, tt.input, append([]string{"images", "edit"}, tt.flags...)...)
			require.Zero(t, result.code, result.stderr)
			got := <-requests
			require.Equal(t, "/images/edits", got.Path)
			require.Equal(t, "application/json", got.Media)
			require.Equal(t, []any{map[string]any{"image_url": "https://example.test/source.png?style=a%2Bb&view=1"}, map[string]any{"file_id": "file-example"}}, got.Body["images"])
			if tt.name == "piped" || tt.name == "short flags" {
				require.Equal(t, "low", got.Body["moderation"])
			} else {
				require.NotContains(t, got.Body, "moderation")
			}
			if tt.name == "piped" {
				require.Equal(t, map[string]any{"file_id": "file-overlay"}, got.Body["markup"])
			}
			assertImageGenerationFiles(t, filepath.Join(home, "Downloads", "gpt-images"), result.stdout, 1, png)
		})
	}
}

func TestMainImageEditSourceHelp(t *testing.T) {
	for _, args := range [][]string{
		{"openai", "images", "edit", "--help"},
		{"openai", "help", "--all", "images", "edit"},
		{"openai", "--base-url", "https://custom.example/v1", "images", "edit", "--help"},
	} {
		got := runMainDispatch(t, "bash", args...)
		require.Zero(t, got.code, got.stderr)
		help := strings.Join(strings.Fields(got.stdout), " ")
		require.Contains(t, help, "[--image=PATH | --reference=SOURCE]")
		require.Contains(t, help, "--image for local files or --reference for a file ID, HTTPS URL, or JSON reference")
		require.Contains(t, help, "images for references")
		require.NotContains(t, help, "Required request inputs: --image, --prompt")
	}
	full := runMainDispatch(t, "bash", "openai", "help", "--all", "images", "edit")
	require.Contains(t, full.stdout, `{"file_id":"file-example"}`)
	for _, opts := range [][]string{nil, {"--format-error", "json"}} {
		args := append([]string{"openai"}, opts...)
		args = append(args, "images", "edit", "--prompt", "fixture")
		got := runMainDispatch(t, "bash", args...)
		require.Equal(t, 1, got.code)
		require.Contains(t, got.stderr, "--image or --reference")
	}
}

func TestMainImageEditRejectsInvalidShorthand(t *testing.T) {
	for _, source := range []string{"https://?private=hidden-marker", "https://private host/hidden-marker", "file-", "source.png"} {
		got := runMainDispatch(t, "bash", "openai", "images", "edit", "--reference", source, "--prompt", "fixture")
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, "hidden-marker")
	}
}
