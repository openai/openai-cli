//go:build !windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageHistoryTerminalJSON(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("terminal check requires Python 3")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("terminal check requires Bash")
	}
	png := imageGenerationPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	work := t.TempDir()
	run := func(args ...string) mainDispatchResult {
		return runFilesReceiptPTY(t, python, bash, work, server.URL, append([]string{"openai"}, args...), map[string]string{"CI": "1"})
	}
	const prompt = "Café\u0085 and tea\u200e"
	got := run("images", "generate", "--prompt", prompt, "--name", "tea", "--output-dir", work, "--inline", "off")
	require.Zero(t, got.code, got.stderr)
	for _, args := range [][]string{
		{"images", "history", "show", "latest"},
		{"--format", "json", "images", "history"},
		{"images", "history", "recipe", "latest"},
	} {
		t.Run(args[len(args)-2], func(t *testing.T) {
			got := run(args...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, `Café\u0085 and tea\u200e`)
			require.NotContains(t, got.stdout, prompt)
			env := []string{"HOME=" + work, "XDG_CONFIG_HOME=" + work, "OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=sk-fake-files-receipt-test"}
			piped := runMainDispatchWithStdin(t, "bash", env, nil, append([]string{"openai"}, args...)...)
			require.Zero(t, piped.code, piped.stderr)
			require.Contains(t, piped.stdout, prompt)
			require.JSONEq(t, piped.stdout, got.stdout)
		})
	}
	node := run("images", "history", "recipe", "latest", "--language", "node")
	require.Zero(t, node.code, node.stderr)
	require.NotContains(t, node.stdout, prompt)
	_, declaration, ok := strings.Cut(node.stdout, "const request = ")
	require.True(t, ok)
	literal, _, ok := strings.Cut(declaration, ";\n")
	require.True(t, ok)
	var request struct{ Prompt string }
	require.NoError(t, json.Unmarshal([]byte(literal), &request))
	require.Equal(t, prompt, request.Prompt)
	conflict := run("images", "history", "list", "--pager", "--browse=false")
	require.Equal(t, 2, conflict.code)
	require.Contains(t, conflict.stderr, "--pager and --browse=false cannot be combined")
}
