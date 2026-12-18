package main

import (
	"encoding/json"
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

func TestMainSpeechStreamContentType(t *testing.T) {
	const event = "data: {\"type\":\"speech.audio.done\"}\n\n"
	formatFile := filepath.Join(t.TempDir(), "format")
	require.NoError(t, os.WriteFile(formatFile, []byte("sse"), 0600))
	for _, tc := range []struct {
		name, flag, stdin string
		media             []string
		body              string
		valid             bool
	}{
		{"html", "sse", "", []string{"text/html"}, "<p>private-marker</p>", false},
		{"missing", "sse", "", nil, event, false},
		{"malformed", "sse", "", []string{"text/event-stream; private-marker"}, event, false},
		{"conflict", "sse", "", []string{"text/event-stream", "text/html"}, event, false},
		{"duplicate", "sse", "", []string{"text/event-stream", "text/event-stream"}, event, false},
		{"file", "@" + formatFile, "", []string{"application/json"}, "{}", false},
		{"stdin", "", `{"stream_format":"sse"}`, []string{"application/json"}, "{}", false},
		{"override with sse", "sse", `{"stream_format":"audio"}`, []string{"audio/mpeg"}, "ID3", false},
		{"override with audio", "audio", `{"stream_format":"sse"}`, []string{"audio/mpeg"}, "ID3\x00\xff", true},
		{"sse", "sse", "", []string{"Text/Event-Stream; charset=utf-8"}, event, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				var body struct {
					Format string `json:"stream_format"`
				}
				want, accept := "sse", "text/event-stream"
				if tc.flag == "audio" {
					want, accept = "audio", "application/octet-stream"
				}
				if r.Header.Get("Accept") != accept {
					t.Error("speech Accept header did not match the selected format")
				}
				if r.Method != http.MethodPost || r.URL.Path != "/audio/speech" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Format != want {
					t.Error("incorrect speech request")
				}
				// A nil slice disables net/http's automatic content sniffing.
				w.Header()["Content-Type"] = tc.media
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			path := filepath.Join(t.TempDir(), "out")
			require.NoError(t, os.WriteFile(path, []byte("previous"), 0600))
			args := []string{"audio", "speech", "create", "--model", "fake-audio-model", "--voice", "alloy", "--input", "sample", "--output", path}
			if tc.flag != "" {
				args = append(args, "--stream-format", tc.flag)
			}
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.stdin)), nil, args...)
			require.Equal(t, int32(1), requests.Load())
			require.Empty(t, got.stdout)
			saved, err := os.ReadFile(path)
			require.NoError(t, err)
			if tc.valid {
				require.Zero(t, got.code, got.stderr)
				require.Equal(t, tc.body, string(saved))
				return
			}
			require.Equal(t, "previous", string(saved))
			require.Equal(t, 1, got.code)
			require.Contains(t, decodeMainStructuredError(t, "json", got.stderr)["message"], "text/event-stream")
			require.NotContains(t, got.stderr, "private-marker")
		})
	}
}

func TestMainSpeechStreamAcceptOverrides(t *testing.T) {
	for _, tc := range []struct {
		name, inherited, literal, want string
	}{
		{"environment", "application/env", "", "application/env"},
		{"flag", "", "application/flag", "application/flag"},
		{"flag overrides environment", "application/env", "application/flag", "application/flag"},
		{"explicit binary", "", "application/octet-stream", "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{}`)
			args := []string{"audio", "speak", "--model", "fake-audio-model", "--voice", "alloy", "--input", "sample", "--stream-format", "sse", "--output", "-"}
			if tc.literal != "" {
				args = append(args, "--header", "accept: "+tc.literal)
			}
			var env []string
			if tc.inherited != "" {
				env = []string{"OPENAI_CUSTOM_HEADERS=ACCEPT: " + tc.inherited}
			}
			got := runShellFileCommand(t, server, nil, env, args...)
			require.Equal(t, []string{tc.want}, globalFlagsOneRequest(t, requests).header.Values("Accept"))
			// A caller override does not make a JSON response a speech stream.
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "text/event-stream")
		})
	}
}
