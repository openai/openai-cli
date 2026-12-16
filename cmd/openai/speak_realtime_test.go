package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/tidwall/gjson"
)

const realtimeSpeechModel = modeldefaults.Speech
const syntheticScript = "@synthetic-untrusted-script 雪"

func serveRealtimeSpeech(t *testing.T, wantAuthorization string, sendAudio func(context.Context, *websocket.Conn)) *httptest.Server {
	t.Helper()
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		if r.Method != "GET" || r.URL.Path != "/custom/v1/realtime" || r.URL.Query().Get("model") != realtimeSpeechModel {
			t.Errorf("unexpected speech route: %s %s", r.Method, r.URL)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != wantAuthorization || r.Header.Get("OpenAI-Project") != "proj_synthetic" {
			t.Error("realtime speech did not preserve the requested key and project")
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		write := func(event string) bool {
			if err := conn.Write(ctx, websocket.MessageText, []byte(event)); err != nil {
				t.Error(err)
				return false
			}
			return true
		}
		if !write(`{"type":"session.created","session":{"type":"realtime"}}`) {
			return
		}
		read := func() gjson.Result {
			_, wire, err := conn.Read(ctx)
			if err != nil {
				t.Error(err)
				return gjson.Result{}
			}
			return gjson.ParseBytes(wire)
		}
		config := read()
		if config.Get("type").Str != "session.update" || config.Get("session.audio.output.voice").Str != "coral" ||
			config.Get("session.audio.output.format.type").Str != "audio/pcm" || config.Get("session.audio.output.format.rate").Int() != 24000 {
			t.Errorf("unexpected session settings: %s", config.Raw)
			return
		}
		if !write(`{"type":"session.updated","session":{"type":"realtime"}}`) {
			return
		}
		create := read()
		if create.Get("type").Str != "response.create" || create.Get("response.input.0.content.0.text").Str != syntheticScript ||
			create.Get("response.conversation").Str != "none" || create.Get("response.output_modalities.0").Str != "audio" {
			t.Errorf("unexpected response request: %s", create.Raw)
			return
		}
		if write(`{"type":"response.created","response":{"id":"resp_synthetic","status":"in_progress"}}`) {
			sendAudio(ctx, conn)
		}
	}))
	t.Cleanup(func() {
		server.Close()
		if n := connections.Load(); n != 1 {
			t.Errorf("sent %d speech requests, want exactly one", n)
		}
	})
	return server
}

func writeSpeechEvent(t *testing.T, ctx context.Context, conn *websocket.Conn, event string) {
	t.Helper()
	if err := conn.Write(ctx, websocket.MessageText, []byte(event)); err != nil {
		t.Error(err)
	}
}

func speechTestCommand(server *httptest.Server) []string {
	return []string{"openai", "--base-url", server.URL + "/custom/v1/", "--project", "proj_synthetic", "speak"}
}

func speechTestArgs(server *httptest.Server, output, format string) []string {
	return append(speechTestCommand(server), "--model", realtimeSpeechModel, "--input", "\\"+syntheticScript, "--voice", "coral", "--response-format", format, "--output", output)
}

func TestMainSpeakRealtime(t *testing.T) {
	pcm := []byte{0x42, 0x80, 0x53, 0x00}
	for _, tc := range []struct {
		name, format, status, header string
	}{
		{"PCM stdout", "pcm", "completed", ""},
		{"model file", "pcm", "completed", ""},
		{"model stdin", "pcm", "completed", ""},
		{"debug trace", "pcm", "completed", ""},
		{"explicit Authorization override", "pcm", "completed", "Bearer synthetic-override"},
		{"explicit Authorization removal", "pcm", "completed", "remove"},
		{"WAV file", "wav", "completed", ""},
		{"incomplete after audio", "wav", "incomplete", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantAuthorization := "Bearer synthetic-speech-key"
			if tc.header != "" {
				wantAuthorization = tc.header
			}
			if tc.header == "remove" {
				wantAuthorization = ""
			}
			server := serveRealtimeSpeech(t, wantAuthorization, func(ctx context.Context, conn *websocket.Conn) {
				writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio_transcript.delta","response_id":"resp_synthetic","delta":"Read this line."}`)
				for _, chunk := range [][]byte{pcm[:1], nil, pcm[1:]} {
					writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.delta","response_id":"resp_synthetic","delta":"`+base64.StdEncoding.EncodeToString(chunk)+`"}`)
				}
				writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.done","response_id":"resp_synthetic"}`)
				writeSpeechEvent(t, ctx, conn, `{"type":"response.done","response":{"id":"resp_synthetic","status":"`+tc.status+`"}}`)
			})
			out := "-"
			if tc.format == "wav" {
				out = filepath.Join(t.TempDir(), "speech.wav")
			}
			env := []string{"OPENAI_API_KEY=synthetic-speech-key", "OPENAI_ADMIN_KEY=synthetic-unused-admin"}
			args := speechTestArgs(server, out, tc.format)
			if tc.header != "" {
				args = append([]string{"openai", "--header", "Authorization: " + wantAuthorization}, args[1:]...)
			}
			debug := tc.name == "debug trace"
			if debug {
				args = append([]string{"openai", "--debug", "--debug-body"}, args[1:]...)
			}
			var input *os.File
			if tc.name == "model file" || tc.name == "model stdin" {
				path := filepath.Join(t.TempDir(), "model")
				ending := "\r\n"
				if tc.name == "model stdin" {
					ending = "\n"
				}
				if err := os.WriteFile(path, []byte(realtimeSpeechModel+ending), 0600); err != nil {
					t.Fatal(err)
				}
				if tc.name == "model stdin" {
					var err error
					input, err = os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					defer input.Close()
					path = "-"
				}
				args = append(speechTestCommand(server), "--model", "@"+path, "--input", "\\"+syntheticScript, "--voice", "coral", "--response-format", tc.format, "--output", out)
			}
			if tc.name == "WAV file" {
				// This is the protected piped request printed by the composer.
				args = append(speechTestCommand(server), "--output", out)
				env = append(env, "OPENAI_UNTRUSTED_STDIN=true")
				file, err := os.CreateTemp(t.TempDir(), "request")
				if err != nil {
					t.Fatal(err)
				}
				defer file.Close()
				if err := json.NewEncoder(file).Encode(map[string]any{
					"input": syntheticScript, "model": realtimeSpeechModel, "voice": "coral", "response_format": "wav", "speed": 1,
				}); err != nil {
					t.Fatal(err)
				}
				if _, err := file.Seek(0, 0); err != nil {
					t.Fatal(err)
				}
				input = file
			}
			got := runMainDispatchWithStdin(t, "bash", env, input, args...)
			if tc.status != "completed" {
				if got.code == 0 || got.stderr == "" || strings.Contains(got.stderr, syntheticScript) || got.stdout != "" {
					t.Fatalf("unexpected failure output: %+v", got)
				}
				if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("incomplete speech left a destination: %v", err)
				}
				return
			}
			if got.code != 0 {
				t.Fatalf("speech failed: %s", got.stderr)
			}
			if out == "-" {
				if debug {
					if strings.Count(got.stderr, "GET /custom/v1/realtime HTTP/") != 1 || strings.Contains(got.stderr, "POST /custom/v1/audio/speech") {
						t.Error("debug trace did not match the single observed WebSocket handshake")
					}
					for _, private := range []string{syntheticScript, "synthetic-speech-key", "synthetic-unused-admin"} {
						if strings.Contains(got.stderr, private) {
							t.Fatal("private speech request appeared in debug trace")
						}
					}
				}
				if !bytes.Equal([]byte(got.stdout), pcm) || (!debug && got.stderr != "") {
					t.Fatalf("PCM stdout=%x stderr=%q", got.stdout, got.stderr)
				}
				return
			}
			wave, err := os.ReadFile(out)
			if err != nil || len(wave) < 44 || string(wave[:4]) != "RIFF" || string(wave[8:12]) != "WAVE" || binary.LittleEndian.Uint32(wave[24:28]) != 24000 || !bytes.HasSuffix(wave, pcm) {
				t.Fatalf("unexpected WAV: %x, err=%v", wave, err)
			}
		})
	}
}

func TestMainSpeakRealtimeRejectsNonStringAudio(t *testing.T) {
	for _, tc := range []struct{ name, delta string }{
		{"null", "null"},
		{"byte array", "[18,52]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := serveRealtimeSpeech(t, "Bearer synthetic-speech-key", func(ctx context.Context, conn *websocket.Conn) {
				writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.delta","response_id":"resp_synthetic","delta":"BIA="}`)
				writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.delta","response_id":"resp_synthetic","delta":`+tc.delta+`}`)
				// The client may close immediately after it rejects the malformed delta.
				_ = conn.Write(ctx, websocket.MessageText, []byte(`{"type":"response.done","response":{"id":"resp_synthetic","status":"completed"}}`))
			})
			out := filepath.Join(t.TempDir(), "speech.pcm")
			original := []byte{0x12, 0x34}
			if err := os.WriteFile(out, original, 0600); err != nil {
				t.Fatal(err)
			}
			env := []string{"OPENAI_API_KEY=synthetic-speech-key"}
			got := runMainDispatchWithEnv(t, "bash", env, speechTestArgs(server, out, "pcm")...)
			if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "The Realtime API returned invalid audio.") {
				t.Errorf("unexpected malformed audio result: %+v", got)
			}
			saved, err := os.ReadFile(out)
			if err != nil || !bytes.Equal(saved, original) {
				t.Fatalf("existing recording changed: %x, err=%v", saved, err)
			}
		})
	}
}

func TestMainSpeakRealtimeInterrupt(t *testing.T) {
	connected, closed := make(chan struct{}), make(chan struct{})
	server := serveRealtimeSpeech(t, "Bearer synthetic-speech-key", func(ctx context.Context, conn *websocket.Conn) {
		close(connected)
		_, _, _ = conn.Read(ctx)
		close(closed)
	})
	dir := t.TempDir()
	out := filepath.Join(dir, "speech.wav")
	binaryPath, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	child, interrupt, verify := imageEditInterruptCommand(t, ctx, binaryPath, dir,
		[]string{"OPENAI_API_KEY=synthetic-speech-key", "HOME=" + dir, "USERPROFILE=" + dir}, speechTestArgs(server, out, "wav")...)
	var diagnostics bytes.Buffer
	child.Stderr = &diagnostics
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case <-connected:
	case err := <-done:
		t.Fatalf("speech exited before interrupt: %v %s", err, &diagnostics)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	started := time.Now()
	if err := interrupt(); err != nil {
		t.Fatal(err)
	}
	waitErr := <-done
	if err := verify(waitErr, diagnostics.Bytes(), time.Since(started)); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) || exit.ExitCode() != 130 {
		t.Fatalf("interrupt exit=%v stderr=%s", waitErr, &diagnostics)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Error("socket remained open after interrupt")
	}
	if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("interrupt left a destination: %v", err)
	}
}

func TestMainAudioHelpRecommendsCurrentModels(t *testing.T) {
	for _, tc := range []struct {
		command string
		model   string
		hint    string
	}{
		{"speak", realtimeSpeechModel, "wav (default) and pcm"},
		{"transcribe", "gpt-transcribe", "--transform text --raw-output"},
	} {
		for _, route := range [][]string{{tc.command}, {"audio", tc.command}} {
			got := runMainDispatch(t, "bash", append([]string{"openai", "help", "--all"}, route...)...)
			help := strings.Join(strings.Fields(got.stdout), " ")
			if got.code != 0 || !strings.Contains(help, tc.model) || !strings.Contains(help, tc.hint) {
				t.Errorf("%v missing current model or output guidance: %s %s", route, help, got.stderr)
			}
			for _, retiring := range []string{"gpt-4o-", "tts-1", "whisper-1"} {
				if strings.Contains(help, retiring) {
					t.Errorf("%v still suggests %s", route, retiring)
				}
			}
		}
	}
}

func TestMainSpeakRealtimeInvalidSpeed(t *testing.T) {
	for _, speed := range []string{"0.1", "1.51", "5"} {
		got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_API_KEY=synthetic-speech-key"},
			"openai", "--base-url", "http://127.0.0.1:1/v1", "audio", "speak",
			"--model", realtimeSpeechModel, "--input", "Test", "--voice", "coral", "--speed", speed, "--output", "-")
		if got.code != 1 || got.stdout != "" || !strings.Contains(got.stderr, "0.25 to 1.5") {
			t.Errorf("speed %s returned incorrect Realtime guidance: %+v", speed, got)
		}
	}
}

func TestMainSpeakRealtimeFileMatchesStdout(t *testing.T) {
	for _, format := range []string{"wav", "pcm"} {
		t.Run(format, func(t *testing.T) {
			generate := func(out string) string {
				t.Helper()
				server := serveRealtimeSpeech(t, "Bearer synthetic-speech-key", func(ctx context.Context, conn *websocket.Conn) {
					writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.delta","response_id":"resp_synthetic","delta":"QoBTAA=="}`)
					writeSpeechEvent(t, ctx, conn, `{"type":"response.output_audio.done","response_id":"resp_synthetic"}`)
					writeSpeechEvent(t, ctx, conn, `{"type":"response.done","response":{"id":"resp_synthetic","status":"completed"}}`)
				})
				got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_API_KEY=synthetic-speech-key"}, speechTestArgs(server, out, format)...)
				if got.code != 0 || out == "-" && got.stderr != "" || out != "-" && got.stdout != "" {
					t.Fatalf("unexpected speech output: %+v", got)
				}
				return got.stdout
			}
			path := filepath.Join(t.TempDir(), "speech."+format)
			generate(path)
			saved, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if stdout := generate("-"); len(saved) == 0 || string(saved) != stdout {
				t.Fatalf("saved %x, stdout %x", saved, stdout)
			}
		})
	}
}

func TestMainSpeakPreservesExplicitModelValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "model")
	for _, tc := range []struct{ name, argument, want string }{
		{"literal", realtimeSpeechModel + "\n", realtimeSpeechModel + "\n"},
		{"provider", "@" + path, "other-provider\r\n"},
		{"multiple lines", "@" + path, realtimeSpeechModel + "\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.want), 0600); err != nil {
				t.Fatal(err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Model string }
				if r.Method != "POST" || r.URL.Path != "/custom/v1/audio/speech" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != tc.want {
					t.Errorf("unexpected speech dispatch: %s %s model=%q", r.Method, r.URL, body.Model)
				}
				w.Header().Set("Content-Type", "audio/pcm")
				_, _ = w.Write([]byte("samples"))
			}))
			defer server.Close()
			args := append(speechTestCommand(server), "--model", tc.argument, "--input", "Test", "--voice", "coral", "--output", "-")
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_API_KEY=synthetic-speech-key"}, args...)
			if got.code != 0 || got.stdout != "samples" || got.stderr != "" {
				t.Fatalf("unexpected speech output: %+v", got)
			}
		})
	}
}

func TestSpeechHelpWarnsAboutLegacyShutdown(t *testing.T) {
	for _, route := range [][]string{{"audio", "speech", "create"}, {"audio", "speak"}, {"speak"}} {
		for _, prefix := range [][]string{{"openai", "help"}, {"openai", "help", "--all"}} {
			args := append(prefix, route...)
			got := runMainDispatch(t, "bash", args...)
			text := strings.Join(strings.Fields(got.stdout), " ")
			if got.code != 0 || !strings.Contains(text, "Speech API models are deprecated and scheduled to shut down on January 6, 2027.") || !strings.Contains(text, realtimeSpeechModel) {
				t.Errorf("%v missing shutdown date or Realtime alternative: %s %s", args, text, got.stderr)
			}
		}
	}
}
