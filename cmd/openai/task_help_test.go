package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainTaskHelpAdminCredentials(t *testing.T) {
	env := []string{"OPENAI_BASE_URL=invalid-help-url", "OPENAI_ADMIN_KEY=synthetic-private-key"}
	for _, path := range []string{
		"projects api-keys list", "admin projects api-keys list", "admin:organization:projects:api-keys list",
		"admin usage completions", "org members invite", "org groups grant", "org usage report", "org audit",
	} {
		t.Run(path, func(t *testing.T) {
			for _, args := range []string{path + " --help", "help --all " + path} {
				got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+args)...)
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				require.NotContains(t, got.stdout, "synthetic-private-key")
				require.Equal(t, 1, strings.Count(got.stdout, "OPENAI_ADMIN_KEY"))
				if strings.HasPrefix(args, "help --all") {
					require.Contains(t, got.stdout, "Key setup: openai help setup admin")
				}
			}
		})
	}
	for _, path := range []string{"files list", "org keys rotation-plan", "responses create", "models list"} {
		for _, args := range []string{path + " --help", "help --all " + path} {
			got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+args)...)
			require.Zero(t, got.code, got.stderr)
			require.NotContains(t, got.stdout, "OPENAI_ADMIN_KEY")
			if path == "org keys rotation-plan" {
				require.NotContains(t, got.stdout, "Key setup:")
			}
		}
	}
}

func TestMainTaskHelpUsageReport(t *testing.T) {
	for _, path := range []string{"admin usage", "admin organization usage", "admin:organization:usage"} {
		for _, args := range []string{path + " --help", "help --all " + path} {
			got := runMainDispatch(t, "bash", strings.Fields("openai "+args)...)
			require.Zero(t, got.code, got.stderr)
			require.Empty(t, got.stderr)
			require.Contains(t, got.stdout, "$ openai admin usage report --since 7d --activity completions --group-by project\n")
		}
	}
}

func testTaskHelpExamples(t *testing.T, shell nativeShell, invocation string) {
	const message = `{"items":[{"type":"message","role":"user","content":"Hello"}]}`
	for _, tc := range []struct{ path, endpoint, body string }{
		{"embeddings create", "/embeddings", `{"model":"text-embedding-3-small","input":["red","blue"]}`},
		{"moderations create", "/moderations", `{"input":["red","blue"]}`},
		{"conversations create", "/conversations", message},
		{"conversations items create", "/conversations/conv_abc123/items", message},
		{"vector-stores search", "/vector_stores/vs_abc123/search", `{"query":["refunds","returns"]}`},
		{"vector-stores files create", "/vector_stores/vs_abc123/files", `{"file_id":"file-abc123"}`},
		{"uploads complete", "/uploads/upload_abc123/complete", `{"part_ids":["part_a","part_b"]}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			work, home := t.TempDir(), t.TempDir()
			short := runNativeShell(t, shell, work, home, "not-a-url", invocation+" "+tc.path+" --help")
			require.Zero(t, short.code, short.stderr)
			var command string
			for line := range strings.SplitSeq(short.stdout, "\n") {
				if example, ok := strings.CutPrefix(strings.TrimSpace(line), "$ "); ok {
					command = example
					break
				}
			}
			require.True(t, strings.HasPrefix(command, invocation+" "+tc.path+" "), short.stdout)
			full := runNativeShell(t, shell, work, home, "not-a-url", invocation+" help --all "+tc.path)
			require.Zero(t, full.code, full.stderr)
			require.Contains(t, full.stdout, "$ "+command+"\n")
			server, requests := globalFlagsServer(t, `{"data":[]}`)
			got := runNativeShell(t, shell, work, home, server.URL, shell.setKey+command)
			require.Zero(t, got.code, got.stderr)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, "POST", req.method)
			require.Equal(t, tc.endpoint, req.path)
			require.JSONEq(t, tc.body, string(req.body))
		})
	}
}
