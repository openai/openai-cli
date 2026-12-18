package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainTypedPagesValidateObjectArrays(t *testing.T) {
	const mixed = `{"object":"list","data":[{"id":"private-marker"},2]}`
	const valid = `{"object":"list","data":[{"id":"first"},{"id":"second"}]}`
	for _, tc := range []struct{ method, command string }{
		{"GET", "vector-stores files content vs_demo file-demo"},
		{"POST", "vector-stores search vs_demo --query demo"},
		{"POST", "admin certificates activate --certificate-id cert_demo"},
		{"POST", "admin:organization:certificates deactivate --certificate-id cert_demo"},
		{"POST", "admin projects certificates activate proj_demo --certificate-id cert_demo"},
		{"POST", "projects certificates deactivate proj_demo --certificate-id cert_demo"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			run := func(body, flags string) mainDispatchResult {
				t.Helper()
				server, requests := globalFlagsServer(t, body)
				got := runMainDispatchWithEnv(t, "bash", globalFlagsEnv(server, "OPENAI_ADMIN_KEY=synthetic-admin"), strings.Fields("openai "+tc.command+" "+flags)...)
				require.Equal(t, tc.method, globalFlagsOneRequest(t, requests).method)
				return got
			}
			for _, body := range []string{
				mixed, `{"data":[null]}`, `{}`, `{"data":[],"error":{"message":"private-marker"}}`,
				`{"data":[],"\u0064ata":[]}`, valid + `{}`, "\x00" + valid,
			} {
				got := run(body, "--format json")
				require.Equal(t, 1, got.code, "%+v", got)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "private-marker")
				require.Contains(t, got.stderr, "data array")
			}
			for _, flags := range []string{"", "--format jsonl --max-items 1", "--transform id --raw-output"} {
				got := run(mixed, flags)
				require.Equal(t, 1, got.code, "%+v", got)
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "private-marker")
			}
			for _, flags := range []string{"--format jsonl", "--transform id --raw-output"} {
				got := run(strings.Replace(valid, "second", "private-marker\xff", 1), flags)
				require.Equal(t, 1, got.code, "%+v", got)
				require.Contains(t, got.stdout, "first")
				require.NotContains(t, got.stdout+got.stderr, "private-marker")
				require.Contains(t, got.stderr, "invalid JSON list item")
			}
			got := run(valid, "--format json")
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, `[{"id":"first"},{"id":"second"}]`, got.stdout)
			got = run(mixed, "--format raw")
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, mixed, got.stdout)
		})
	}
}
