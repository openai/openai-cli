package cli_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/stretchr/testify/require"
)

func TestDecisionsPlaygroundRecipe(t *testing.T) {
	doc, err := os.ReadFile("../../docs/decisions-playground.md")
	require.NoError(t, err)
	document := strings.ReplaceAll(string(doc), "\r\n", "\n")
	_, afterFence, found := strings.Cut(document, "\n```json\n")
	require.True(t, found, "recipe must include a JSON request example")
	sample, _, found := strings.Cut(afterFence, "\n```\n")
	require.True(t, found, "recipe JSON example must have a closing fence")

	// Match the Playground export shape with a synthetic one-pixel PNG.
	// The numeric field is a synthetic serialization probe, not a documented API parameter.
	const temperature = "0.12345678901234567890123"
	const imageBody = `{
		"model":"gpt-6-luna",
		"temperature":` + temperature + `,
		"input":[{"role":"user","content":[
			{"type":"input_text","text":"Check this sample."},
			{"type":"input_image","image_url":"data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGNgYGD4DwABBAEAX+XDSwAAAABJRU5ErkJggg=="}
		]}],
		"questions":[{"type":"predicate","instructions":"Is a sample image present?"}]
	}`
	const usage = `{"input_tokens":42,"input_tokens_details":{"cached_tokens":0,"cache_write_tokens":0},"output_tokens":0,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":42}`
	const imageAnswer = `{
		"model":"gpt-6-luna",
		"answers":[{"type":"predicate","name":null,"probability":0.95}],
		"usage":` + usage + `
	}`
	const answers = `{
		"model":"gpt-6-luna",
		"answers":[
			{"type":"choice","name":"team","choice":"returns","probabilities":[{"value":"returns","probability":1}],"confidence":1},
			{"type":"predicate","name":"damaged","probability":0.95},
			{"type":"score","name":"severity","score":1,"probabilities":[{"value":1,"label":"high","probability":1}],"confidence":1}
		],
		"usage":` + usage + `
	}`
	binary := filepath.Join(t.TempDir(), "openai.exe")
	mocktest.CopyCLI(t, binary)

	for _, test := range []struct {
		name, body, response, diagnostic string
		status                           int
	}{
		{name: "documented ticket", body: sample, response: answers, status: http.StatusOK},
		{name: "Playground image export", body: imageBody, response: imageAnswer, status: http.StatusOK},
		{
			name: "permission denied", body: sample, status: http.StatusForbidden,
			response:   `{"error":{"message":"Decisions is unavailable for this project.","type":"permission_error"}}`,
			diagnostic: "Decisions is unavailable for this project.",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			requests := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request: %v", err)
					http.Error(w, "could not read request", http.StatusBadRequest)
					return
				}
				if r.Method != http.MethodPost || r.URL.Path != "/v1/decisions" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				if contentType := r.Header.Get("Content-Type"); contentType != "application/json" {
					t.Errorf("content type = %q, want application/json", contentType)
				}
				select {
				case requests <- string(body):
				default:
					t.Error("CLI sent more than one request")
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(test.status)
				_, _ = io.WriteString(w, test.response)
			}))
			defer server.Close()

			path := filepath.Join(t.TempDir(), "request.json")
			require.NoError(t, os.WriteFile(path, []byte(test.body), 0o600))
			request, err := os.Open(path)
			require.NoError(t, err)
			defer request.Close()
			command := exec.CommandContext(t.Context(), binary, "--base-url", server.URL+"/v1",
				"--api-key", "synthetic-test-key", "--format", "json", "decisions", "create")
			command.Env = []string{"FORCE_COLOR=0", "OPENAI_UNTRUSTED_STDIN=true"}
			command.Stdin = request
			var stdout, stderr bytes.Buffer
			command.Stdout = &stdout
			command.Stderr = &stderr
			err = command.Run()
			if test.diagnostic == "" {
				require.NoError(t, err, "CLI stderr: %s", &stderr)
				require.Empty(t, stderr.String())
				require.JSONEq(t, test.response, stdout.String())
			} else {
				var exit *exec.ExitError
				require.ErrorAs(t, err, &exit)
				require.Equal(t, 1, exit.ExitCode())
				require.Empty(t, stdout.String())
				require.Contains(t, stderr.String(), test.diagnostic)
			}
			select {
			case got := <-requests:
				require.JSONEq(t, test.body, got)
				if test.body == imageBody {
					var fields map[string]json.RawMessage
					require.NoError(t, json.Unmarshal([]byte(got), &fields))
					require.Equal(t, temperature, string(fields["temperature"]))
				}
			default:
				t.Fatal("CLI sent no request")
			}
		})
	}
}
