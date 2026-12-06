package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainResponsesImageContextCompression(t *testing.T) {
	for _, op := range []struct{ command, path string }{
		{"create", "/responses"},
		{"compact", "/responses/compact"},
	} {
		for _, tc := range []struct {
			name  string
			flags []string
			image map[string]any
		}{
			{"omitted", nil, nil},
			{"empty object", []string{"--image", `{}`}, map[string]any{}},
			{"object", []string{"--image", `{"context_compression":"enabled"}`}, map[string]any{"context_compression": "enabled"}},
			{"nested", []string{"--image.context-compression", "disabled"}, map[string]any{"context_compression": "disabled"}},
			{"automatic", []string{"--image.context-compression", "auto"}, map[string]any{"context_compression": "auto"}},
		} {
			t.Run(op.command+"/"+tc.name, func(t *testing.T) {
				// The API resolves auto to a concrete policy in the response.
				response := `{}`
				if tc.image["context_compression"] == "auto" {
					response = `{"image":{"context_compression":"enabled"}}`
				}
				server, requests := globalFlagsServer(t, response)
				args := []string{"openai", "--format", "json", "responses", op.command, "--model", "synthetic", "--input", "fixture"}
				got := runMainDispatchWithEnv(t, "", globalFlagsEnv(server), append(args, tc.flags...)...)
				require.Equal(t, 0, got.code, got.stderr)
				req := globalFlagsOneRequest(t, requests)
				require.Equal(t, http.MethodPost, req.method)
				require.Equal(t, op.path, req.path)

				want := map[string]any{"model": "synthetic", "input": "fixture"}
				if tc.image != nil {
					want["image"] = tc.image
				}
				var body map[string]any
				require.NoError(t, json.Unmarshal(req.body, &body))
				require.Equal(t, want, body)
				require.JSONEq(t, response, got.stdout)
			})
		}
	}
}

func TestMainResponsesImageHelp(t *testing.T) {
	for _, command := range []string{"create", "compact"} {
		t.Run(command, func(t *testing.T) {
			got := runMainDispatch(t, "bash", "openai", "help", "--all", "responses", command)
			require.Equal(t, 0, got.code, got.stderr)
			_, after, found := strings.Cut(got.stdout, "--image=JSON")
			require.True(t, found, "expected JSON image options in help")
			help, _, _ := strings.Cut(after, "\n\n")
			require.Contains(t, help, `--image '{"context_compression":"enabled"}'`)
			require.Contains(t, help, "--image.context-compression")
			require.NotContains(t, help, "Default: {}")
		})
	}
}
