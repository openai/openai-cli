package cli_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/mocktest"
	"github.com/stretchr/testify/require"
)

func TestResponsesIntegerFlagWireValue(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "openai")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	mocktest.CopyCLI(t, binary)
	for _, tc := range []struct {
		input string
		want  int64
	}{
		{"100", 100}, {"0100", 100}, {"0108", 108}, {"0o100", 64}, {"0x64", 100},
	} {
		t.Run(tc.input, func(t *testing.T) {
			received := make(chan int64, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/responses" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				var body struct {
					MaxOutputTokens int64 `json:"max_output_tokens"`
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Errorf("decode body: %v", err)
				}
				received <- body.MaxOutputTokens
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"resp_synthetic","object":"response","status":"completed","output":[]}`)
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			command := exec.CommandContext(ctx, binary, "--base-url", server.URL, "--api-key", "synthetic-key", "--format", "json", "responses", "create", "--model", "synthetic-model", "--input", "Synthetic fixture", "--max-output-tokens", tc.input)
			command.Env = []string{"FORCE_COLOR=0"}
			output, err := command.CombinedOutput()
			require.NoError(t, err, "%s", output)
			select {
			case got := <-received:
				require.Equal(t, tc.want, got)
			default:
				t.Fatal("CLI sent no request")
			}
		})
	}
}
