package main

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/stretchr/testify/require"
)

func TestMainResponsesAsk(t *testing.T) {
	const document = `{"input":"literal","model":"from-document","stream":false}`
	for _, route := range []string{"ask", "responses ask"} {
		t.Run(route, func(t *testing.T) {
			server, requests := globalFlagsServer(t, answerOnlyResponse)
			for _, tc := range []struct{ prompt, stdin string }{
				{"What is a vector store?", ""},
				{"@missing.txt", ""},
				{"Summarize", document},
				{"@-", "model: override\ninput: @missing.txt\n"},
				{"Explain", "@missing.txt\n世界\n"},
			} {
				var stdin *os.File
				want := map[string]any{"model": modeldefaults.Responses, "input": tc.prompt}
				if tc.stdin != "" {
					stdin = shellFileInput(t, []byte(tc.stdin))
					want["instructions"], want["input"] = tc.prompt, tc.stdin
				}
				env := globalFlagsEnv(server, "OPENAI_CLI_TEST_RESPONSES_SERVER="+server.URL)
				args := append([]string{"openai", "--base-url", "https://api.openai.com/v1"}, taskRouteArgs(route, tc.prompt)...)
				got := runMainDispatchWithStdin(t, "", env, stdin, args...)
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				require.Equal(t, "Hello!\n\nNext paragraph.\n", got.stdout)
				req := globalFlagsOneRequest(t, requests)
				require.Equal(t, http.MethodPost, req.method)
				require.Equal(t, "/v1/responses", req.path)
				var body map[string]any
				require.NoError(t, json.Unmarshal(req.body, &body))
				require.Equal(t, want, body)
			}
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), nil,
				taskRouteArgs(route, "--model", "chosen", "--store=false", "Summarize")...)
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, answerOnlyResponse, got.stdout)
			var body map[string]any
			require.NoError(t, json.Unmarshal(globalFlagsOneRequest(t, requests).body, &body))
			require.Equal(t, map[string]any{"model": "chosen", "store": false, "input": document, "instructions": "Summarize"}, body)
		})
	}
	// The same bytes still describe a whole request for the existing API command.
	server, requests := globalFlagsServer(t, answerOnlyResponse)
	got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), nil, "responses", "create")
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, document, string(globalFlagsOneRequest(t, requests).body))
}

func TestMainResponsesAskWaitsForPipe(t *testing.T) {
	server, requests := globalFlagsServer(t, answerOnlyResponse)
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	// A vector search can take longer than the automatic request input probe.
	done := make(chan error, 1)
	go func() {
		time.Sleep(250 * time.Millisecond)
		_, err := io.WriteString(writer, "Returns within 30 days.\n")
		writer.Close()
		done <- err
	}()
	got := runMainDispatchWithStdin(t, "", globalFlagsEnv(server), reader, "openai", "ask", "Summarize")
	require.NoError(t, <-done)
	require.Zero(t, got.code, got.stderr)
	require.JSONEq(t, `{"input":"Returns within 30 days.\n","instructions":"Summarize"}`, string(globalFlagsOneRequest(t, requests).body))
}

func TestMainResponsesAskInvalidInput(t *testing.T) {
	server, requests := globalFlagsServer(t, answerOnlyResponse)
	for _, args := range [][]string{{"ask"}, {"responses", "ask", " "}, {"ask", "private-prompt", "private-extra"}} {
		got := runReadableCommand(t, server, args...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, "prompt")
		require.NotContains(t, got.stderr, "private-")
	}
	for _, text := range []string{"", " \n", "\xff"} {
		got := runMainDispatchWithStdin(t, "", globalFlagsEnv(server), shellFileInput(t, []byte(text)), "openai", "ask", "Summarize")
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.Contains(t, got.stderr, "UTF-8")
	}
	for _, flags := range [][]string{{"--model", "@-"}, {"--format", "json", "--answer-only"}} {
		stdin := shellFileInput(t, []byte("unread"))
		got := runMainDispatchWithStdin(t, "", globalFlagsEnv(server), stdin, append([]string{"openai", "ask", "Summarize"}, flags...)...)
		require.NotZero(t, got.code)
		pos, err := stdin.Seek(0, io.SeekCurrent)
		require.NoError(t, err)
		require.Zero(t, pos)
	}
	require.Empty(t, requests)
}
