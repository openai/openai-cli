package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMainTranslateRealtime(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic FFmpeg helper uses a POSIX shell")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "clip 雪.wav")
	const pcm = "audio!"
	require.NoError(t, os.WriteFile(path, []byte(pcm), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\nexec /bin/cat\n"), 0700))
	modelFile := filepath.Join(dir, "model")
	require.NoError(t, os.WriteFile(modelFile, []byte(modeldefaults.Translation+"\r\n"), 0600))
	for _, tc := range []struct {
		name, target, want string
		route, flags       []string
	}{
		{"late captions", "en", "first last\n", []string{"audio", "translate"}, nil},
		{"raw text", "fr", "first last", []string{"--format", "raw", "translate"}, []string{"--target-language", "fr", "--response-format", "text"}},
		{"extraction", "en", "first last\n", []string{"--transform", "text", "--raw-output", "audio:translations", "create"}, nil},
		{"piped JSON", "fr", "first last\n", []string{"audio", "translations", "create"}, nil},
		{"disconnect", "en", "", []string{"audio", "translate"}, nil},
		{"missing delta", "en", "", []string{"audio", "translate"}, nil},
		{"null delta", "en", "", []string{"audio", "translate"}, nil},
		{"no text", "en", "", []string{"audio", "translate"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "GET" || r.URL.Path != "/v1/realtime/translations" || r.URL.Query().Get("model") != modeldefaults.Translation {
					t.Error("wrong file translation route")
					http.NotFound(w, r)
					return
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-key" || strings.Contains(r.Header.Get("Content-Type"), "multipart") {
					t.Error("incorrect Realtime headers")
				}
				ws, err := websocket.Accept(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.CloseNow()
				ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
				defer cancel()
				send := func(data string) {
					if err := ws.Write(ctx, websocket.MessageText, []byte(data)); err != nil {
						t.Error(err)
					}
				}
				receive := func(kind string) gjson.Result {
					var raw json.RawMessage
					if err := wsjson.Read(ctx, ws, &raw); err != nil {
						t.Error(err)
					}
					event := gjson.ParseBytes(raw)
					if event.Get("type").Str != kind {
						t.Errorf("expected %s", kind)
					}
					return event
				}
				send(`{"type":"session.created"}`)
				audio := receive("session.update").Get("session.audio")
				if audio.Get("output.language").Str != tc.target || audio.Get("input.transcription").Exists() {
					t.Error("unexpected translation settings")
				}
				send(`{"type":"session.updated"}`)
				if receive("session.input_audio_buffer.append").Get("audio").Str != base64.StdEncoding.EncodeToString([]byte(pcm)) {
					t.Error("wrong audio bytes")
				}
				send(`{"type":"session.input_transcript.delta","delta":"private source"}`)
				if tc.name != "no text" {
					send(`{"type":"session.output_transcript.delta","delta":"first "}`)
				}
				receive("session.close")
				switch tc.name {
				case "disconnect":
					return
				case "missing delta":
					send(`{"type":"session.output_transcript.delta"}`)
				case "null delta":
					send(`{"type":"session.output_transcript.delta","delta":null}`)
				case "no text":
				default:
					send(`{"type":"session.output_transcript.delta","delta":"last"}`)
				}
				// A client can already have aborted a malformed stream.
				_ = ws.Write(ctx, websocket.MessageText, []byte(`{"type":"session.closed"}`))
			}))
			defer server.Close()
			args := append([]string{"openai", "--base-url", server.URL + "/v1/"}, tc.route...)
			var stdin *os.File
			if tc.name == "piped JSON" {
				var err error
				stdin, err = os.CreateTemp(t.TempDir(), "input")
				require.NoError(t, err)
				defer stdin.Close()
				require.NoError(t, json.NewEncoder(stdin).Encode(map[string]string{"file": path, "model": modeldefaults.Translation, "target_language": tc.target}))
				_, err = stdin.Seek(0, 0)
				require.NoError(t, err)
			} else {
				args = append(args, "--file", path, "--model", "@"+modelFile)
				args = append(args, tc.flags...)
			}
			got := runMainDispatchWithStdin(t, "bash", []string{"PATH=" + dir, "OPENAI_API_KEY=synthetic-key", "OPENAI_ADMIN_KEY=unused-admin"}, stdin, args...)
			require.EqualValues(t, 1, calls.Load(), got.stderr)
			require.Equal(t, tc.want, got.stdout)
			if tc.want == "" {
				require.NotZero(t, got.code)
				require.NotEmpty(t, got.stderr)
				require.NotContains(t, got.stderr, "private source")
				require.NotContains(t, got.stderr, "remain available")
			} else {
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
			}
		})
	}
}

func TestMainTranslateRejectsIncompatibleInputsBeforeOpeningFile(t *testing.T) {
	for _, tc := range []struct {
		args    []string
		message string
	}{
		{[]string{"--response-format", "srt"}, "json or text"},
		{[]string{"--response-format", "verbose_json"}, "json or text"},
		{[]string{"--prompt", "private"}, "Omit --prompt"},
		{[]string{"--temperature", "0"}, "Omit --prompt"},
		{[]string{"--target-language", "invalid"}, "supported --target-language"},
	} {
		args := []string{"openai", "audio", "translate", "--model", modeldefaults.Translation, "--file", "missing.wav"}
		got := runMainDispatch(t, "bash", append(args, tc.args...)...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, tc.message)
		require.NotContains(t, got.stderr, "private")
	}
	input, err := os.CreateTemp(t.TempDir(), "input")
	require.NoError(t, err)
	defer input.Close()
	_, err = input.WriteString("model: whisper-1\nfile: missing.wav\ntarget_language: fr\n")
	require.NoError(t, err)
	_, err = input.Seek(0, 0)
	require.NoError(t, err)
	got := runMainDispatchWithStdin(t, "bash", nil, input, "openai", "audio", "translate")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "--target-language requires")
}

func TestMainTranslateHelpExplainsModelDifferences(t *testing.T) {
	for _, route := range [][]string{{"audio", "translate"}, {"translate"}, {"audio", "translations", "create"}, {"audio:translations", "create"}} {
		got := runMainDispatch(t, "bash", append([]string{"openai", "help", "--all"}, route...)...)
		require.Zero(t, got.code, got.stderr)
		help := strings.Join(strings.Fields(got.stdout), " ")
		for _, text := range []string{"Translate a saved recording", modeldefaults.Translation, "--target-language", "Whisper", "February 26, 2027"} {
			require.Contains(t, help, text, route)
		}
	}
	got := runMainDispatch(t, "bash", "openai", "help", "--all", "audio", "transcribe")
	require.Zero(t, got.code, got.stderr)
	help := strings.Join(strings.Fields(got.stdout), " ")
	require.Contains(t, help, "For gpt-transcribe, repeat --languages")
	require.Contains(t, help, "--transform text --raw-output")
	require.Contains(t, help, "Whisper supports verbose_json for timestamps")
	require.Contains(t, help, "GPT-4o Transcribe Diarize supports diarized_json for speaker labels")
	require.Contains(t, help, "February 26, 2027")
}
