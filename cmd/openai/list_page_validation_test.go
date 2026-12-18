package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainListRejectsMalformedPages(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string
		body  string
		later bool
	}{
		{"first", []string{"files", "list", "--format", "json"}, `{"data":[{"id":"private-marker"},2],"has_more":false}`, false},
		{"second", []string{"files", "list", "--format", "json"}, `{"data":[{},null],"has_more":false}`, true},
		{"jsonl", []string{"files", "list", "--format", "jsonl"}, `{"data":[{},"private-marker"],"has_more":false}`, true},
		{"missing", []string{"files", "list"}, `{"has_more":false,"message":"private-marker"}`, false},
		{"invalid continuation", []string{"files", "list"}, `{"data":[],"has_more":1}`, false},
		{"models", []string{"models", "list", "--format", "json"}, `{"object":"list","data":{}}`, false},
		{"filter", []string{"vector-stores", "list", "--name", "demo"}, `{"data":null}`, false},
		{"bounded", []string{"files", "list", "--max-items", "1", "--format", "json"}, `{"data":[{"id":"first"},false]}`, false},
		{"project alias", []string{"projects", "list", "--format", "json"}, `{"data":["private-marker"]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if requests.Add(1) == 1 && tc.later {
					io.WriteString(w, resourceFilePage([]string{"file_a"}, true))
					return
				}
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			args := append([]string{"openai", "--format-error", "json"}, tc.args...)
			result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic", "OPENAI_ADMIN_KEY=synthetic"}, args...)
			require.Equal(t, 1, result.code)
			require.Contains(t, decodeMainStructuredError(t, "json", result.stderr)["message"], "invalid list page")
			require.NotContains(t, result.stderr+result.stdout, "private-marker")
			if !tc.later {
				require.Equal(t, int32(1), requests.Load())
				require.Empty(t, result.stdout)
				return
			}
			require.Equal(t, int32(2), requests.Load())
			if tc.name == "jsonl" {
				require.Contains(t, result.stdout, "file_a")
			} else {
				assertFiniteJSONListPartial(t, result.stdout, "file_a")
			}
		})
	}
}

func TestMainNonObjectListResponses(t *testing.T) {
	const raw = `{"object":"list","data":["response.completed"]}`
	for _, args := range [][]string{
		{"webhooks", "event-types", "list", "--format", "json"},
		{"files", "list", "--format", "raw"},
	} {
		server, _ := globalFlagsServer(t, raw)
		got := runReadableCommand(t, server, args...)
		require.Zero(t, got.code, got.stderr)
		require.JSONEq(t, raw, got.stdout)
	}
}
