package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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
		{"flags", "", []string{"--reference", `{"image_url":"https://example.test/source.png"}`, "--reference", `{"file_id":"file-example"}`, "--prompt", "Test edit"}},
		{"piped", `{"images":[{"image_url":"https://example.test/source.png"},{"file_id":"file-example"}],"markup":{"file_id":"file-overlay"},"moderation":"low","prompt":"Test edit"}`, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("OPENAI_UNTRUSTED_STDIN", "true")
			home := t.TempDir()
			result := runImageGeneration(t, server, home, tt.input, append([]string{"images", "edit"}, tt.flags...)...)
			require.Zero(t, result.code, result.stderr)
			got := <-requests
			require.Equal(t, "/images/edits", got.Path)
			require.Equal(t, "application/json", got.Media)
			require.Equal(t, []any{map[string]any{"image_url": "https://example.test/source.png"}, map[string]any{"file_id": "file-example"}}, got.Body["images"])
			if tt.name == "piped" {
				require.Equal(t, "low", got.Body["moderation"])
				require.Equal(t, map[string]any{"file_id": "file-overlay"}, got.Body["markup"])
			}
			assertImageGenerationFiles(t, filepath.Join(home, "Downloads", "gpt-images"), result.stdout, 1, png)
		})
	}
}
