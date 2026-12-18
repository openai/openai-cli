package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainStreamContentType(t *testing.T) {
	const completed = `{"type":"response.completed","response":{"id":"resp_fixture","output":[]}}`
	for _, tc := range []struct {
		name, media, body, stdin string
		args                     []string
		want                     string
		valid                    bool
	}{
		{"json", "application/json", completed, "", []string{"responses", "create", "--input", "hi", "--stream=true"}, "", false},
		{"document", "application/problem+json", completed, `{"stream":true,"input":"hi"}`, []string{"responses", "create", "--request-file", "-"}, "", false},
		{"retrieve", "text/html; charset=utf-8", "<b>private-marker</b>", "", []string{"responses", "retrieve", "resp_fixture", "--stream=true"}, "", false},
		{"chat", "application/json", completed, "", []string{"chat", "completions", "create", "--model", "demo", "--message", `{"role":"user","content":"hi"}`, "--stream=true"}, "", false},
		{"image", "application/json", completed, "", []string{"images", "generate", "--prompt", "hi", "--stream=true"}, "", false},
		{"image stdin", "application/json", completed, `{"stream":true,"prompt":"hi"}`, []string{"images", "generate"}, "", false},
		{"completion", "application/json", completed, "", []string{"completions", "create", "--model", "demo", "--prompt", "hi", "--stream=true"}, "", false},
		{"malformed", "text/event-stream; private-marker", completed, "", []string{"responses", "create", "--input", "hi", "--stream=true"}, "", false},
		{"sse", "Text/Event-Stream; charset=utf-8", "data: " + completed + "\n\n", "", []string{"responses", "create", "--input", "hi", "--stream=true"}, completed + "\n", true},
		{"empty", "text/event-stream", "", "", []string{"responses", "create", "--input", "hi", "--stream=true"}, "", true},
		{"resumed", "text/event-stream", ": keep-alive\n\n", "", []string{"responses", "retrieve", "resp_fixture", "--stream=true", "--starting-after", "10"}, "", true},
		{"json override", "application/json", completed, `{"stream":true,"input":"hi"}`, []string{"responses", "create", "--stream=false"}, completed + "\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", tc.media)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			args := append([]string{"openai", "--format", "jsonl", "--format-error", "json"}, tc.args...)
			got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_API_KEY=synthetic", "OPENAI_BASE_URL=" + server.URL}, shellFileInput(t, []byte(tc.stdin)), args...)
			require.Equal(t, int32(1), requests.Load())
			require.Equal(t, tc.want, got.stdout)
			if tc.valid {
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				return
			}
			require.Equal(t, 1, got.code)
			require.Contains(t, decodeMainStructuredError(t, "json", got.stderr)["message"], "text/event-stream")
			require.NotContains(t, got.stderr, "private-marker")
		})
	}
}

func TestMainTranscriptionIgnoresStreamFlag(t *testing.T) {
	// whisper-1 can ignore stream=true and return a completed transcript.
	// The SSE decoder cannot render this as a successful event stream.
	server := readableAudioServer(t, "audio:transcriptions", "application/json", `{"text":"private-marker"}`)
	file := filepath.Join(t.TempDir(), "sample.wav")
	require.NoError(t, os.WriteFile(file, []byte("synthetic audio"), 0600))
	args := []string{"audio:transcriptions", "create", "--model", "whisper-1", "--file", file}
	got := runReadableCommand(t, server, append(args, "--stream=true")...)
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "Omit --stream")
	require.NotContains(t, got.stderr, "private-marker")

	plain := runReadableCommand(t, server, args...)
	require.Zero(t, plain.code, plain.stderr)
	require.Contains(t, plain.stdout, "private-marker")
}
