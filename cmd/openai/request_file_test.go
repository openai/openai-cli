package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMainRequestFileWaitsForPipedRequest(t *testing.T) {
	const response = `{"id":"resp_synthetic","object":"response","output":[]}`
	server, requests := globalFlagsServer(t, response)
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { reader.Close() })
	t.Cleanup(func() { writer.Close() })

	// The flags already make a valid request. A readiness probe would dispatch
	// that request while the producer still prepares its store preference.
	written := make(chan error, 1)
	time.AfterFunc(350*time.Millisecond, func() {
		_, err := io.WriteString(writer, `{"model":"from-document","store":false}`)
		writer.Close()
		written <- err
	})
	got := runShellFileCommand(t, server, reader, nil, "responses", "create",
		"--request-file", "-", "--model", "from-flag", "--input", "synthetic")
	require.NoError(t, <-written)
	require.Equal(t, 0, got.code, got.stderr)
	require.Empty(t, got.stderr)
	require.JSONEq(t, response, got.stdout)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, http.MethodPost, req.method)
	require.Equal(t, "/responses", req.path)
	require.JSONEq(t, `{"model":"from-flag","input":"synthetic","store":false}`, string(req.body))
}

func TestMainRequestFileNamedYAMLLeavesStdinUnread(t *testing.T) {
	const response = `{"id":"chatcmpl_synthetic","object":"chat.completion","choices":[]}`
	server, requests := globalFlagsServer(t, response)
	path := filepath.Join(t.TempDir(), "whole request.yaml")
	document := "model: from-file\nmessages:\n  - role: user\n    content: synthetic\n"
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))
	const unrelated = `{"store":true}`
	stdin := shellFileInput(t, []byte(unrelated))

	got := runShellFileCommand(t, server, stdin, nil, "chat", "completions", "create",
		"--request-file", path, "--model", "from-flag")
	require.Equal(t, 0, got.code, got.stderr)
	require.Empty(t, got.stderr)
	require.JSONEq(t, response, got.stdout)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, http.MethodPost, req.method)
	require.Equal(t, "/chat/completions", req.path)
	require.JSONEq(t, `{"model":"from-flag","messages":[{"role":"user","content":"synthetic"}]}`, string(req.body))
	left, err := io.ReadAll(stdin)
	require.NoError(t, err)
	require.Equal(t, unrelated, string(left))
}

func TestMainRequestFileNamedDocumentWithExplicitStdinField(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
	path := filepath.Join(t.TempDir(), "request.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"model":"synthetic","store":false}`), 0600))
	stdin := shellFileInput(t, []byte("synthetic input\n"))
	got := runShellFileCommand(t, server, stdin, nil, "responses", "create", "--request-file", path, "--input", "@-")
	require.Equal(t, 0, got.code, got.stderr)
	require.JSONEq(t, `{"model":"synthetic","store":false,"input":"synthetic input\n"}`, string(globalFlagsOneRequest(t, requests).body))
}

func TestMainRequestFileAndStdinCanReadSameRegularFile(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	const source = "model: synthetic\n"
	stdin := shellFileInput(t, []byte(source))
	got := runShellFileCommand(t, server, stdin, nil, "responses", "create",
		"--request-file", stdin.Name(), "--input", "@-")
	require.Equal(t, 0, got.code, got.stderr)
	require.JSONEq(t, `{"model":"synthetic","input":"model: synthetic\n"}`, string(globalFlagsOneRequest(t, requests).body))
}

func TestMainRequestFileEmbeddedReferenceCannotClaimStdin(t *testing.T) {
	const document = `{"model":"synthetic","input":"@-"}`
	path := filepath.Join(t.TempDir(), "request.json")
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))
	for _, untrusted := range []string{"true", "false"} {
		t.Run("untrusted="+untrusted, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
			const unrelated = "synthetic unrelated input"
			stdin := shellFileInput(t, []byte(unrelated))
			got := runShellFileCommand(t, server, stdin, []string{"OPENAI_UNTRUSTED_STDIN=" + untrusted},
				"responses", "create", "--request-file", path)
			if untrusted == "true" {
				require.Equal(t, 0, got.code, got.stderr)
				require.JSONEq(t, document, string(globalFlagsOneRequest(t, requests).body))
			} else {
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.Empty(t, requests)
			}
			left, err := io.ReadAll(stdin)
			require.NoError(t, err)
			require.Equal(t, unrelated, string(left))
		})
	}
}

func TestMainRequestFileUntrustedStdinPreservesLiteralFileReference(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
	path := filepath.Join(t.TempDir(), "local-input")
	require.NoError(t, os.WriteFile(path, []byte("synthetic local file content"), 0600))
	document, err := json.Marshal(map[string]string{"model": "synthetic", "input": "@" + path})
	require.NoError(t, err)
	got := runShellFileCommand(t, server, shellFileInput(t, document), []string{"OPENAI_UNTRUSTED_STDIN=true"},
		"responses", "create", "--request-file=-")
	require.Equal(t, 0, got.code, got.stderr)
	require.JSONEq(t, string(document), string(globalFlagsOneRequest(t, requests).body))
}

func TestMainRequestFileRejectsInvalidInputsBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name        string
		args        []string
		input       string
		leavesStdin bool
	}{
		{"two stdin targets", []string{"responses", "create", "--model", "synthetic", "--input", "@-", "--request-file", "-"}, `{"synthetic-marker":true}`, true},
		{"stdin alias conflict", []string{"responses", "create", "--input", "@-", "--request-file", "/dev/stdin"}, `{"synthetic-marker":true}`, true},
		{"duplicate source", []string{"responses", "create", "--request-file", "-", "--request-file", "-"}, `{"model":"synthetic","input":"synthetic-marker"}`, true},
		{"invalid document", []string{"responses", "create", "--model", "synthetic", "--input", "synthetic", "--request-file", "-"}, "synthetic-marker: [}", false},
		{"empty document", []string{"responses", "create", "--model", "synthetic", "--input", "synthetic", "--request-file", "-"}, "", false},
		{"scalar document", []string{"responses", "create", "--model", "synthetic", "--input", "synthetic", "--request-file", "-"}, "synthetic-marker", false},
		{"multiple documents", []string{"responses", "create", "--model", "synthetic", "--input", "synthetic", "--request-file", "-"}, "store: true\n---\nstore: false\n", false},
		{"unsupported command", []string{"models", "list", "--request-file", "-"}, `{"synthetic-marker":true}`, true},
		{"unsupported sibling", []string{"responses", "delete", "resp_synthetic", "--request-file", "-"}, `{"synthetic-marker":true}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{}`)
			stdin := shellFileInput(t, []byte(tc.input))
			got := runShellFileCommand(t, server, stdin, nil, tc.args...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			var diagnostic struct{ Message string }
			require.NoError(t, json.Unmarshal([]byte(got.stderr), &diagnostic))
			require.NotEmpty(t, diagnostic.Message)
			require.NotContains(t, got.stderr, "synthetic-marker")
			require.Empty(t, requests)
			if tc.leavesStdin {
				left, err := io.ReadAll(stdin)
				require.NoError(t, err)
				require.Equal(t, tc.input, string(left))
			}
		})
	}
}

func TestMainRequestFileHelp(t *testing.T) {
	for _, args := range [][]string{
		{"responses", "create"}, {"decisions", "create"},
		{"chat", "completions", "create"}, {"chat:completions", "create"},
		{"responses", "input-tokens", "count"}, {"responses:input-tokens", "count"},
		{"chat", "completions", "export"}, {"chat:completions", "export"},
	} {
		server, requests := globalFlagsServer(t, `{}`)
		stdin := shellFileInput(t, []byte("for the next command"))
		got := runShellFileCommand(t, server, stdin, nil, append(args, "--request-file", "-", "--help")...)
		require.Equal(t, 0, got.code, got.stderr)
		require.Empty(t, got.stderr)
		require.Contains(t, got.stdout, "help --all "+strings.Join(args, " "))
		full := runShellFileCommand(t, server, stdin, nil, append([]string{"help", "--all"}, args...)...)
		require.Zero(t, full.code, full.stderr)
		for _, help := range []string{got.stdout, full.stdout} {
			text := strings.Join(strings.Fields(help), " ")
			require.Contains(t, text, "--request-file - to wait for piped JSON or YAML")
			require.Contains(t, text, "Automatic detection can miss delayed input")
		}
		detail := runShellFileCommand(t, server, stdin, nil, append(args, "-h", "--request-file")...)
		require.Equal(t, 0, detail.code, detail.stderr)
		require.Empty(t, detail.stderr)
		require.Contains(t, detail.stdout, "--request-file=PATH|-")
		require.Contains(t, strings.Join(strings.Fields(detail.stdout), " "), "Use - to wait for the pipe to close")
		require.Empty(t, requests)
		left, err := io.ReadAll(stdin)
		require.NoError(t, err)
		require.Equal(t, "for the next command", string(left))
	}
}

func TestMainPipedRequestBudget(t *testing.T) {
	document := []byte(`{"model":"fixture","input":"synthetic"}`)
	for _, flag := range [][]string{nil, {"--request-file", "-"}} {
		server, requests := globalFlagsServer(t, `{"object":"response","output":[]}`)
		args := append([]string{"responses", "create"}, flag...)
		result := runShellFileCommand(t, server, shellFileInput(t, document), []string{"OPENAI_MAX_PIPED_INPUT_BYTES=4"}, args...)
		require.NotZero(t, result.code)
		require.Contains(t, result.stderr, "OPENAI_MAX_PIPED_INPUT_BYTES")
		require.NotContains(t, result.stderr, "synthetic")
		require.Empty(t, result.stdout)
		require.Empty(t, requests)
		result = runShellFileCommand(t, server, shellFileInput(t, document), []string{"OPENAI_MAX_PIPED_INPUT_BYTES=100"}, args...)
		require.Zero(t, result.code, result.stderr)
		require.JSONEq(t, string(document), string(globalFlagsOneRequest(t, requests).body))
	}
}

func TestMainUntrustedPipedRequestLimit(t *testing.T) {
	const limit = 64 << 20
	const document = `{"model":"fixture","input":"synthetic"}`
	// Padding keeps the wire request small while exercising the exact stdin byte count.
	padding := strings.Repeat(" ", limit-len(document))
	for _, tc := range []struct {
		name        string
		size        int
		requestFile bool
		env         []string
		wantReject  bool
	}{
		{"ordinary without a budget", limit + 1, false, nil, false},
		{"untrusted at explicit limit", limit, true, []string{"OPENAI_UNTRUSTED_STDIN=true", "OPENAI_MAX_PIPED_INPUT_BYTES=67108864"}, false},
		{"untrusted above explicit limit", limit + 1, false, []string{"OPENAI_UNTRUSTED_STDIN=true", "OPENAI_MAX_PIPED_INPUT_BYTES=67108864"}, true},
		{"untrusted request file above explicit limit", limit + 1, true, []string{"OPENAI_UNTRUSTED_STDIN=1", "OPENAI_MAX_PIPED_INPUT_BYTES=67108864"}, true},
		{"untrusted without a budget", limit + 1, true, []string{"OPENAI_UNTRUSTED_STDIN=true"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{"object":"response","output":[]}`)
			args := []string{"responses", "create"}
			if tc.requestFile {
				args = append(args, "--request-file", "-")
			}
			source := io.MultiReader(strings.NewReader(padding[:tc.size-len(document)-1]), strings.NewReader(document))
			result := runPipedDocument(t, server, " ", source, tc.env, args...)
			if tc.wantReject {
				require.NotZero(t, result.code)
				require.Contains(t, result.stderr, "OPENAI_MAX_PIPED_INPUT_BYTES")
				require.Empty(t, result.stdout)
				require.Empty(t, requests)
				return
			}
			require.Zero(t, result.code, result.stderr)
			require.JSONEq(t, document, string(globalFlagsOneRequest(t, requests).body))
		})
	}
}

func TestMainLargePipedRequestValues(t *testing.T) {
	// Keep the cases sequential. Exercise complete values through decoding and HTTP dispatch.
	// The value alone exceeds 64 MiB, even before the JSON envelope.
	payload := strings.Repeat("x", (64<<20)+1)
	for _, tc := range []struct {
		name, prefix, suffix, path, field string
		args                              []string
	}{
		{"responses", `{"model":"fixture","input":"`, `"}`, "/responses", "input", []string{"responses", "create"}},
		{"chat", `{"model":"fixture","messages":[{"role":"user","content":"`, `"}]}`, "/chat/completions", "messages.0.content", []string{"chat", "completions", "create", "--request-file", "-"}},
	} {
		for _, mode := range []string{"ordinary", "untrusted"} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				var env []string
				if mode == "untrusted" {
					env = []string{"OPENAI_UNTRUSTED_STDIN=true"}
				}
				server, requests := globalFlagsServer(t, `{}`)
				source := io.MultiReader(strings.NewReader(payload), strings.NewReader(tc.suffix))
				got := runPipedDocument(t, server, tc.prefix, source, env, tc.args...)
				require.Zero(t, got.code, got.stderr)
				request := globalFlagsOneRequest(t, requests)
				require.Equal(t, tc.path, request.path)
				if value := gjson.GetBytes(request.body, tc.field).String(); value != payload {
					t.Fatalf("received an incorrect %s value of length %d, want %d bytes", tc.field, len(value), len(payload))
				}
			})
		}
	}
}

func runPipedDocument(t *testing.T, server *httptest.Server, prefix string, source io.Reader, env []string, args ...string) mainDispatchResult {
	t.Helper()
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	t.Cleanup(func() { reader.Close() })
	t.Cleanup(func() { writer.Close() })
	// Seed the pipe so implicit input is ready when the command starts.
	_, err = io.WriteString(writer, prefix)
	require.NoError(t, err)
	written := make(chan error, 1)
	go func() {
		_, err := io.Copy(writer, source)
		writer.Close()
		written <- err
	}()
	result := runShellFileCommand(t, server, reader, env, args...)
	reader.Close()
	require.NoError(t, <-written)
	return result
}
