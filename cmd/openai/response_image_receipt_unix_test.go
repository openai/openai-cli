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

func TestMainResponseImageReceiptTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("the terminal receipt test requires Python 3")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("the terminal receipt test requires Bash")
	}
	item := responseImageItem("ig_fixture", responseImageFixture)
	response := strings.Replace(answerOnlyResponse, `"output":[`, `"output":[`+item+",", 1)
	for _, tc := range []struct {
		name        string
		flags       []string
		stream      bool
		wantReceipt bool
	}{
		{name: "readable", wantReceipt: true},
		{name: "repeated stream completion", stream: true, wantReceipt: true},
		{name: "quiet", flags: []string{"--quiet"}},
		{name: "JSON", flags: []string{"--format", "json"}},
		{name: "raw", flags: []string{"--transform", "id", "--raw-output"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.stream {
					w.Header().Set("Content-Type", "text/event-stream")
					event := `{"type":"response.output_item.done","output_index":0,"item":` + item + "}"
					writeStreamingTextEvent(w, event)
					writeStreamingTextEvent(w, event)
					writeStreamingTextEvent(w, `{"type":"response.completed","response":`+response+"}")
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()

			work := t.TempDir()
			folder := filepath.Join(work, "images")
			require.NoError(t, os.Mkdir(folder, 0o700))
			existing := filepath.Join(folder, "response-image-1.png")
			require.NoError(t, os.WriteFile(existing, []byte("keep"), 0o600))

			args := append([]string{"openai"}, tc.flags...)
			args = append(args, "responses", "retrieve", "resp_fixture")
			if tc.stream {
				args = append(args, "--stream=true")
			}
			env := map[string]string{"CI": "1", "NO_COLOR": "1"}
			plain := runFilesReceiptPTY(t, python, bash, work, server.URL, args, env)
			got := runFilesReceiptPTY(t, python, bash, work, server.URL, append(args, "--image-output-dir", "images"), env)
			require.Zero(t, plain.code, plain.stderr)
			require.Zero(t, got.code, got.stderr)
			require.Equal(t, plain.stdout, got.stdout)
			expected := plain.stderr
			if tc.wantReceipt {
				expected += "Saved image: images/response-image-1-2.png\n"
			}
			require.Equal(t, expected, got.stderr)
			before, err := os.ReadFile(existing)
			require.NoError(t, err)
			require.Equal(t, "keep", string(before))
			entries, err := os.ReadDir(folder)
			require.NoError(t, err)
			require.Len(t, entries, 2)
			require.FileExists(t, filepath.Join(folder, "response-image-1-2.png"))
		})
	}
}
