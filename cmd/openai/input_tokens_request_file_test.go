package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var inputTokenCountRoutes = [][]string{
	{"responses", "input-tokens", "count"},
	{"responses:input-tokens", "count"},
}

func TestMainInputTokensRequestFile(t *testing.T) {
	for _, route := range inputTokenCountRoutes {
		t.Run(strings.Join(route, " "), func(t *testing.T) {
			for _, source := range []string{"file", "immediate pipe", "delayed pipe"} {
				t.Run(source, func(t *testing.T) {
					const response = `{"object":"response.input_tokens","input_tokens":7}`
					const document = `{"model":"from-document","input":"synthetic","instructions":"from-document"}`
					server, requests := globalFlagsServer(t, response)
					var stdin *os.File
					var written chan error
					path := "-"
					if source == "file" {
						path = filepath.Join(t.TempDir(), "request with spaces.json")
						require.NoError(t, os.WriteFile(path, []byte(document), 0600))
						stdin = shellFileInput(t, []byte("unrelated stdin"))
					} else {
						reader, writer, err := os.Pipe()
						require.NoError(t, err)
						t.Cleanup(func() { reader.Close(); writer.Close() })
						stdin = reader
						written = make(chan error, 1)
						delay := time.Duration(0)
						if source == "delayed pipe" {
							// Exceeds the Windows 10ms readiness probe. Explicit input must wait.
							delay = 350 * time.Millisecond
						}
						time.AfterFunc(delay, func() {
							_, err := io.WriteString(writer, document)
							writer.Close()
							written <- err
						})
					}
					args := append(append([]string{}, route...), "--request-file", path, "--model", "from-flag")
					got := runShellFileCommand(t, server, stdin, nil, args...)
					if written != nil {
						require.NoError(t, <-written)
					}
					require.Equal(t, 0, got.code, got.stderr)
					require.Empty(t, got.stderr)
					require.JSONEq(t, response, got.stdout)
					req := globalFlagsOneRequest(t, requests)
					require.Equal(t, http.MethodPost, req.method)
					require.Equal(t, "/responses/input_tokens", req.path)
					require.JSONEq(t, `{"model":"from-flag","input":"synthetic","instructions":"from-document"}`, string(req.body))
					if source == "file" {
						left, err := io.ReadAll(stdin)
						require.NoError(t, err)
						require.Equal(t, "unrelated stdin", string(left))
					}
				})
			}
		})
	}
}

func TestMainInputTokensRequestFileInvalid(t *testing.T) {
	for _, route := range inputTokenCountRoutes {
		for _, tc := range []struct {
			name, document string
			flags          []string
		}{
			{"malformed", "synthetic-private-marker: [}", nil},
			{"empty", "", nil},
			{"conflicting stdin", `{"input":"synthetic-private-marker"}`, []string{"--input", "@-"}},
		} {
			t.Run(strings.Join(route, " ")+"/"+tc.name, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{}`)
				stdin := shellFileInput(t, []byte(tc.document))
				args := append(append([]string{}, route...), "--request-file", "-", "--model", "synthetic")
				args = append(args, tc.flags...)
				got := runShellFileCommand(t, server, stdin, nil, args...)
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "synthetic-private-marker")
				require.Empty(t, requests)
				if tc.name == "conflicting stdin" {
					require.Contains(t, got.stderr, "both use stdin")
					left, err := io.ReadAll(stdin)
					require.NoError(t, err)
					require.Equal(t, tc.document, string(left))
				}
			})
		}
	}
}

func TestMainInputTokensRequestFileProvenance(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	path := filepath.Join(t.TempDir(), "request.yaml")
	require.NoError(t, os.WriteFile(path, []byte("model: synthetic\ninput: '@missing-private-file'\n"), 0600))
	got := runShellFileCommand(t, server, shellFileInput(t, nil), []string{"OPENAI_UNTRUSTED_STDIN=true"},
		"responses", "input-tokens", "count", "--request-file", path)
	require.Equal(t, 0, got.code, got.stderr)
	require.JSONEq(t, `{"model":"synthetic","input":"@missing-private-file"}`, string(globalFlagsOneRequest(t, requests).body))
}
