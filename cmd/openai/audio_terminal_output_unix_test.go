//go:build !windows

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainRawAudioTerminalAndPipe(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required to open a PTY")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for the PTY harness")
	}
	work := t.TempDir()
	input := filepath.Join(work, "input.wav")
	require.NoError(t, os.WriteFile(input, []byte("synthetic audio"), 0600))

	// The marker uses a single, harmless direction mark. Ordinary RTL text,
	// subtitles, event framing, and machine bytes must retain their meaning.
	const transcript = "עברית\tpart\u200eone\n"
	const events = ": " + transcript + "data: {\"type\":\"speech.audio.done\"}\n\n"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, events)
		case "/v1/audio/translations", "/v1/audio/transcriptions":
			w.Header().Set("Content-Type", "text/plain")
			_, _ = io.WriteString(w, transcript)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	speech := []string{"audio", "speak", "--model", "gpt-4o-mini-tts", "--input", "sample", "--voice", "coral", "--stream-format", "sse"}
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"transcription", []string{"audio", "transcribe", "--file", input, "--model", "whisper-1", "--response-format", "text"}, transcript},
		{"translation", []string{"audio", "translate", "--file", input, "--model", "whisper-1", "--response-format", "text"}, transcript},
		{"speech", speech, events},
		{"speech stdout", append(append([]string{}, speech...), "--output", "-"), events},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"openai", "--format", "raw"}, tc.args...)
			result := runFilesReceiptPTY(t, python, bash, work, server.URL+"/v1/", args)
			require.Equal(t, 0, result.code, "%s", result.stderr)
			require.Equal(t, strings.ReplaceAll(tc.want, "\u200e", `\u200e`), result.stdout)
			piped := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL + "/v1/", "OPENAI_API_KEY=synthetic-audio-key"}, args...)
			require.Equal(t, 0, piped.code, "%s", piped.stderr)
			require.Equal(t, tc.want, piped.stdout)
		})
	}
	t.Run("reject non-event speech", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, "\x1b[31mprivate-marker")
		}))
		defer server.Close()
		args := append([]string{"openai"}, speech...)
		got := runFilesReceiptPTY(t, python, bash, work, server.URL+"/v1/", append(args, "--output", "-"))
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, "text/event-stream")
		require.NotContains(t, got.stderr, "private-marker")
	})
}
