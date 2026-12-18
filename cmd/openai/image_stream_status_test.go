package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageStreamStatusBeforeProjection(t *testing.T) {
	source, _ := imageUploadSource(t)
	for _, route := range []struct {
		kind string
		args []string
	}{
		{"image_generation", []string{"images", "generate", "--prompt", "sample"}},
		{"image_edit", imageUploadArgs("edit", source)},
	} {
		partial := `{"type":"` + route.kind + `.partial_image","partial_image_index":0,"b64_json":"YQ=="}`
		done := `{"type":"` + route.kind + `.completed","b64_json":"Yg=="}`
		failed := `{"type":"` + route.kind + `.failed","message":"private-marker"}`
		apiError := `{"type":"error","message":"private-marker"}`
		for _, tc := range []struct {
			name   string
			events []string
			flags  []string
			want   string
			fail   bool
		}{
			{"empty", nil, []string{"--format", "jsonl"}, "", true},
			{"done sentinel", []string{"[DONE]"}, []string{"--format", "yaml"}, "", true},
			{"error", []string{apiError, done}, []string{"--format", "jsonl"}, apiError + "\n", true},
			{"partial", []string{partial}, []string{"--format", "jsonl"}, partial + "\n", true},
			{"failed projection", []string{partial, failed, done}, []string{"--format", "yaml", "--transform", "type", "--raw-output"}, route.kind + ".partial_image\n" + route.kind + ".failed\n", true},
			{"completed", []string{partial, done}, []string{"--format", "jsonl"}, partial + "\n" + done + "\n", false},
			{"late preview", []string{done, partial}, []string{"--format", "jsonl"}, done + "\n" + partial + "\n", false},
			{"limited", []string{partial, done}, []string{"--format", "jsonl", "--max-items", "1"}, partial + "\n", false},
		} {
			t.Run(route.kind+"/"+tc.name, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					io.Copy(io.Discard, r.Body)
					w.Header().Set("Content-Type", "text/event-stream")
					for _, event := range tc.events {
						io.WriteString(w, "data: "+event+"\n\n")
					}
				}))
				defer server.Close()
				args := append([]string{"--format-error", "text", "--stream=true"}, tc.flags...)
				got := runImageGeneration(t, server, t.TempDir(), "", append(route.args, args...)...)
				require.Equal(t, int32(1), calls.Load(), got.stderr)
				require.Equal(t, tc.want, got.stdout, got.stderr)
				require.Equal(t, tc.fail, got.code != 0, got.stderr)
				require.Equal(t, tc.fail, got.stderr != "")
				require.NotContains(t, got.stderr, "private-marker")
			})
		}
	}
}
