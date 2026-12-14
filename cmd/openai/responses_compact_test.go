package main

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainResponsesCompactTools(t *testing.T) {
	const clock = `{"type":"clock"}`
	const search = `{"type":"web_search"}`
	for _, command := range []string{"responses", "beta:responses"} {
		for _, tc := range []struct {
			name  string
			flags []string
			tools string
		}{
			{"single", []string{"--tool", clock}, `[{"type":"clock"}]`},
			{"repeated", []string{"--tool", clock, "--tool", search}, `[{"type":"clock"},{"type":"web_search"}]`},
			{"array", []string{"--tool", `[{"type":"clock"}]`}, `[{"type":"clock"}]`},
			{"yaml and object", []string{"--tool", "[{type: clock}]", "--tool", search}, `[{"type":"clock"},{"type":"web_search"}]`},
			{"empty", []string{"--tool", "[]"}, `[]`},
			{"null", []string{"--tool", "null"}, `null`},
		} {
			t.Run(command+"/"+tc.name, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{"object":"response.compaction","output":[]}`)
				args := []string{"openai", "--format", "json", command, "compact", "--model", "synthetic", "--input", "fixture"}
				got := runMainDispatchWithEnv(t, "", globalFlagsEnv(server), append(args, tc.flags...)...)
				require.Equal(t, 0, got.code, got.stderr)
				req := globalFlagsOneRequest(t, requests)
				require.Equal(t, http.MethodPost, req.method)
				require.Equal(t, "/responses/compact", req.path)
				require.JSONEq(t, `{"model":"synthetic","input":"fixture","tools":`+tc.tools+`}`, string(req.body))
			})
		}
		for _, invalid := range []string{"[null]", "[{},null]"} {
			t.Run(command+"/"+invalid, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{}`)
				got := runMainDispatchWithEnv(t, "", globalFlagsEnv(server),
					"openai", command, "compact", "--model", "synthetic", "--input", "fixture", "--tool", invalid)
				require.NotZero(t, got.code)
				require.Contains(t, got.stderr, "--tool")
				require.Empty(t, requests)
			})
		}
	}
}
