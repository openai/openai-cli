//go:build !windows

package main

import (
	"io"
	"net/http"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainUsageReportJSONTerminalPreservesRedirectedBytes(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for Unix usage-report PTY checks")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for Unix usage-report PTY checks")
	}
	const result = `{"object":"organization.usage.completions.result","project_id":"p\u202e\u009b\u007f-\\u202e-東京","input_tokens":1,"output_tokens":1,"num_model_requests":1}`
	server, _ := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, usageReportPage(result, "", false))
	})
	args := usageReportArgs("--activity", "completions", "--from", "2026-10-01", "--to", "2026-10-08", "--format", "json")
	pipe := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), args...)
	require.Zero(t, pipe.code, "%+v", pipe)
	require.Empty(t, pipe.stderr)
	require.Contains(t, pipe.stdout, "p\u202e\u009b\u007f-"+`\\u202e-東京`)

	tty := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, map[string]string{
		"OPENAI_ADMIN_KEY": "synthetic-usage-report-admin", "TERM": "dumb", "NO_COLOR": "1",
	})
	require.Zero(t, tty.code, "%+v", tty)
	require.Empty(t, tty.stderr)
	want := strings.ReplaceAll(pipe.stdout, "\u202e\u009b\u007f", `\u202e\u009b\u007f`)
	require.Equal(t, want, tty.stdout)
	require.JSONEq(t, pipe.stdout, tty.stdout)
}
