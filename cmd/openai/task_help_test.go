package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainTaskHelpRemainingInputs(t *testing.T) {
	for _, tc := range []struct{ args, remaining string }{
		{"embeddings create --model private", "--input or --input-structured"},
		{"embeddings create --input-structured=@private", "--model"},
		{"batches create --endpoint private", "--completion-window, --input-file-id"},
		{"batches download private", "--output=PATH"},
		{"vector-stores search private", "--query or --query-structured"},
		{"vector-stores search --store-name private", "--query or --query-structured"},
		{"vector-stores search --name private", "--query or --query-structured"},
		{"vector-stores files retrieve --file-id private", "--vector-store-id or --store-name"},
		{"vector-stores files retrieve --store-name private", "--file-id"},
		{"beta chatkit sessions create --workflow.id private", "--user"},
		{"admin groups users create --group-id private", "--user-id"},
		{"org keys cleanup --project-id private", "--unused-before=TEXT"},
		{"uploads create --bytes 0 --filename private", "--mime-type, --purpose"},
	} {
		t.Run(tc.args, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=invalid-help-url"}, strings.Fields("openai "+tc.args+" --help")...)
			require.Zero(t, got.code, got.stderr)
			require.Empty(t, got.stderr)
			require.NotContains(t, got.stdout, "private")
			require.Contains(t, got.stdout, "\n  Still needed: "+tc.remaining+"\n")
			require.NotContains(t, got.stdout, "Required request inputs:")
		})
	}
}

func TestMainTaskHelpRequestObject(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"id":"conv_test","object":"conversation"}`)
	env := globalFlagsEnv(server)
	args := []string{"openai", "conversations", "update", "conv_test"}
	help := runMainDispatchWithEnv(t, "bash", env, append(args, "--help")...)
	require.Zero(t, help.code, help.stderr)
	require.Contains(t, help.stdout, "--metadata=JSON")
	require.NotContains(t, help.stdout, "--metadata=TEXT=VALUE")
	require.Contains(t, help.stdout, "Still needed: --metadata\n  JSON/YAML keys: metadata.")
	require.Empty(t, requests)

	got := runMainDispatchWithEnv(t, "bash", env, append(args, `--metadata={"team":"demo"}`)...)
	require.Zero(t, got.code, got.stderr)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, "/conversations/conv_test", req.path)
	require.JSONEq(t, `{"metadata":{"team":"demo"}}`, string(req.body))
}

func TestMainTaskHelpKeepsReferenceOutsidePartialCommands(t *testing.T) {
	for _, tc := range []struct{ reference, withInput string }{
		{"embeddings create --help", "embeddings create --model private --input private --help"},
		{"vector-stores files retrieve --help", "vector-stores files retrieve private --file-id private --help"},
		{"chat completions create --help", "chat completions create --model private --request-file @private --help"},
		{"files upload --help", "files upload private --help"},
		{"images edit --help", "images edit --prompt private --help"},
		{"vector-stores search --help", "vector-stores search private extra --help"},
		{"vector-stores search --help", "vector-stores search --store-name private --vector-store-id private --help"},
		{"vector-stores files retrieve --help", "vector-stores files retrieve --store-name private private --help"},
		{"embeddings create -h --input", "embeddings create --model private -h --input"},
		{"help --all embeddings create", "--all embeddings create --model private --help"},
	} {
		t.Run(tc.withInput, func(t *testing.T) {
			run := func(args string) string {
				got := runMainDispatch(t, "bash", strings.Fields("openai "+args)...)
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				return got.stdout
			}
			require.Equal(t, run(tc.reference), run(tc.withInput))
		})
	}
}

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
			require.Contains(t, got.stdout, "$ openai admin usage report --since 7d --activity completions\n")
		}
	}
}

func testTaskHelpExamples(t *testing.T, shell nativeShell, invocation string) {
	const message = `{"items":[{"role":"user","content":"Hi"}]}`
	for _, tc := range []struct{ path, endpoint, body string }{
		{"embeddings create", "/embeddings", `{"model":"text-embedding-3-small","input":["hi","bye"]}`},
		{"moderations create", "/moderations", `{"input":["hi","bye"]}`},
		{"conversations create", "/conversations", message},
		{"conversations items create", "/conversations/conv_1/items", message},
		{"vector-stores search", "/vector_stores/vs_abc123/search", `{"query":["fees","taxes"]}`},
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
