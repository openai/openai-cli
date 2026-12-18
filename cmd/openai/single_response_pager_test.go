package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainSingleResponsePagersDetectIncompleteOutput(t *testing.T) {
	for _, tc := range []struct{ cmd, method, item string }{
		{"models list", "GET", `{"id":"model_a","object":"model"}`},
		{"vector-stores files content vs_demo file-demo", "GET", `{"type":"text","text":"first"}`},
		{"vector-stores:files content vs_demo file-demo", "GET", `{"type":"text","text":"first"}`},
		{"vector-stores search vs_demo --query example", "POST", `{"file_id":"file_a","score":1,"filename":"a","content":[]}`},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			const empty = `{"data":[],"has_more":true}`
			body := `{"data":[` + tc.item + `],"has_more":true,"next":"private-marker","next_page":"private-marker"}`
			run := func(response, flags string) mainDispatchResult {
				t.Helper()
				server, requests := globalFlagsServer(t, response)
				got := runReadableCommand(t, server, strings.Fields(tc.cmd+" "+flags)...)
				require.Equal(t, tc.method, globalFlagsOneRequest(t, requests).method)
				return got
			}
			for _, flags := range []string{"--format json", "--format jsonl", "--format json --max-items 2"} {
				got := run(body, flags)
				require.Equal(t, 1, got.code, "%+v", got)
				require.Contains(t, got.stderr, "incomplete")
				require.NotContains(t, got.stderr, "private-marker")
				if flags == "--format jsonl" {
					require.JSONEq(t, tc.item, got.stdout)
				} else {
					require.JSONEq(t, "["+tc.item+"]", got.stdout+"]")
				}
			}
			got := run(empty, "--format json")
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			got = run(body, "--format json --max-items 1")
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, "["+tc.item+"]", got.stdout)
			got = run(body, "--format raw")
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, body, got.stdout)
			if tc.cmd == "models list" {
				got = run(body, "--filter id=other --format json")
				require.Equal(t, 1, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "incomplete")
			}
		})
	}
}
