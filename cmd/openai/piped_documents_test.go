package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainPipedRequestDocuments(t *testing.T) {
	for _, route := range [][]string{{"responses", "create"}, {"responses", "input-tokens", "count"}} {
		t.Run(strings.Join(route, " "), func(t *testing.T) {
			for _, tc := range []struct {
				name, input string
				invalid     bool
			}{
				{"two documents", "model: synthetic\ninput: first-private-marker\n---\ninput: second-private-marker\n", true},
				{"trailing empty document", "model: synthetic\ninput: first-private-marker\n---\n", true},
				{"leading empty document", "---\n---\nmodel: synthetic\ninput: first-private-marker\n", true},
				{"malformed second document", "model: synthetic\ninput: first-private-marker\n---\nsecond-private-marker: [}\n", true},
				{"YAML directive", "%YAML 1.2\n---\nmodel: synthetic\ninput: first-private-marker\n", false},
				{"directive then empty document", "%YAML 1.2\n---\n---\nmodel: synthetic\ninput: first-private-marker\n", true},
				{"directive and trailing empty document", "%YAML 1.2\n---\nmodel: synthetic\ninput: first-private-marker\n---\n", true},
				{"malformed UTF-8 in YAML", "model: synthetic\ninput: first-private-marker\xff\n", true},
				{"truncated UTF-8 after BOM", "\ufeffinput: first-private-marker\xf0\x9f", true},
				{"invalid UTF-8 in JSON", "{\"input\":\"first-private-marker\xff\"}", true},
				{"YAML", "model: synthetic\ninput: first-private-marker\n", false},
				{"JSON", `{"model":"synthetic","input":"first-private-marker"}`, false},
				{"BOM and alias", "\ufeff---\nmodel: synthetic\ninput: &prompt first-private-marker\ninstructions: *prompt\n", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[],"input_tokens":7}`)
					got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.input)), nil, route...)
					if tc.invalid {
						require.NotZero(t, got.code)
						require.Contains(t, got.stderr, "Could not parse piped input as YAML or JSON")
						require.NotContains(t, got.stderr, "private-marker")
						require.Empty(t, requests, "invalid input must not send an HTTP request")
						return
					}
					require.Zero(t, got.code, got.stderr)
					req := globalFlagsOneRequest(t, requests)
					require.Contains(t, string(req.body), `"input":"first-private-marker"`)
				})
			}
		})
	}
}
