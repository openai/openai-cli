package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
)

func TestResponsesCreateMediaReplay(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "openai.exe")
	mocktest.CopyCLI(t, binary)

	for _, route := range []struct {
		name    string
		command []string
		path    string
	}{
		{"stable", []string{"responses", "create"}, "/responses"},
		{"beta", []string{"beta", "responses", "create"}, "/responses?beta=true"},
	} {
		for _, replay := range []struct {
			name      string
			execution string
			audioType string
		}{
			{"server-diagnostic", "server", ""},
			{"client-diagnostic", "client", ""},
			{"client-wav", "client", "wav"},
			{"client-m4a", "client", "mp4"},
			{"server-pcm", "server", "pcm"},
		} {
			t.Run(route.name+"/"+replay.name, func(t *testing.T) {
				execution := replay.execution
				type object = map[string]any
				audio := object{"type": "input_audio", "file_id": "file-audio"}
				source, id := "video_id", "clip"
				if execution == "server" {
					source, id = "file_id", "file-video"
					data := "AQID"
					if route.name == "stable" && replay.audioType == "" {
						// Exercise a large inline payload via stdin, beyond OS argument limits.
						data = strings.Repeat("A", 32<<20) + data
					}
					audio = object{"type": "input_audio", "audio_url": "data:audio/wav;base64," + data}
				}
				var output any = "Try a shorter interval."
				modalities := []any{"audio"}
				if replay.audioType != "" {
					// Use distinct frames to detect reordering as well as lost nested media.
					output = object{
						"frames": []any{
							object{"timestamp_seconds": 0.0, "image_url": "data:image/png;base64,AQID"},
							object{"timestamp_seconds": 0.5, "image_url": "data:image/jpeg;base64,BAUG"},
						},
						"audio": object{"start_seconds": 0.0, "audio_url": "data:audio/" + replay.audioType + ";base64,BwgJ"},
					}
					modalities = []any{"frames", "audio"}
				}
				readCall := object{
					"type": "video_read_call", "id": "vrc_1", "call_id": "call_1",
					"execution": execution, source: id, "status": "completed",
					"start_seconds": 0.0, "end_seconds": 1.0, "modalities": modalities,
				}
				if replay.audioType != "" {
					readCall["frames"] = object{"fps": 2.0}
				}
				input := []any{
					object{"role": "user", "content": []any{
						object{"type": "input_text", "text": "Describe this clip."},
						audio,
						object{"type": "input_video_reference", "execution": execution, source: id},
					}},
					object{
						"type": "video_metadata_call", "id": "vmc_1", "call_id": "meta",
						"execution": execution, source: id,
					},
					object{
						"type": "video_metadata_call_output", "call_id": "meta", "execution": execution,
						"output": object{"width": 32.0, "height": 32.0, "duration_seconds": 1.0, "source_fps": 2.0, "has_audio": true},
					},
					readCall,
					object{
						"type": "video_read_call_output", "call_id": "call_1",
						"execution": execution, "status": "completed", "output": output,
					},
				}
				tool := object{"type": "video_read", "execution": execution}
				encoded, err := json.Marshal(input)
				if err != nil {
					t.Fatal(err)
				}
				toolJSON, err := json.Marshal(tool)
				if err != nil {
					t.Fatal(err)
				}

				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					if r.Method != http.MethodPost || r.URL.RequestURI() != route.path {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
					}
					var body struct {
						Model string
						Input []any
						Tools []any
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
						t.Errorf("decode request: %v", err)
					}
					if body.Model != "model_synthetic" || !reflect.DeepEqual(body.Tools, []any{tool}) {
						t.Error("model or video tool changed")
					}
					if len(body.Input) != len(input) {
						t.Errorf("got %d input items, want %d", len(body.Input), len(input))
					} else {
						for i, item := range input {
							if !reflect.DeepEqual(body.Input[i], item) {
								t.Errorf("input[%d] changed or arrived out of order", i)
							}
						}
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","status":"completed","output":[]}`)
				}))
				defer server.Close()

				args := append([]string{"--base-url", server.URL}, route.command...)
				args = append(args, "--model", "model_synthetic", "--input-structured", "@-", "--tool", string(toolJSON))
				cmd := exec.CommandContext(t.Context(), binary, args...)
				cmd.Env = []string{"OPENAI_API_KEY=fake-project-key"}
				cmd.Stdin = bytes.NewReader(encoded)
				if err := cmd.Run(); err != nil {
					t.Fatalf("running CLI: %v", err)
				}
				if n := calls.Load(); n != 1 {
					t.Fatalf("sent %d requests, want 1", n)
				}
			})
		}
	}
}
