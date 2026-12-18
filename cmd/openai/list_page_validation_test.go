package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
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
		{"legacy project alias", []string{"admin:organization:projects", "list", "--format", "jsonl"}, `{"data":["private-marker"]}`, false},
		{"watch disabled", []string{"batches", "list", "--watch=false", "--format", "jsonl"}, `{"data":[{"id":"batch_kept"},null],"has_more":false}`, false},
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

func TestMainBatchWatchMalformedPage(t *testing.T) {
	const partial = `{"data":[{"id":"batch_kept"},null],"has_more":false}`
	for _, tc := range []struct {
		name, format, body, diagnostic string
	}{
		{"partial JSONL", "jsonl", partial, "list item without a valid ID"},
		{"partial text", "text", partial, "list item without a valid ID"},
		{"first item", "jsonl", `{"data":[null],"has_more":false}`, "list item without a valid ID"},
		{"continuation", "jsonl", `{"data":[{"id":"batch_kept"}],"has_more":1}`, "unfamiliar list response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, tc.body)
			got := runReadableCommand(t, server, "--format", tc.format, "batches", "list", "--watch", "--watch-count", "1")
			require.Equal(t, "/batches", globalFlagsOneRequest(t, requests).path)
			require.Equal(t, 1, got.code)
			switch {
			case tc.body != partial:
				require.Empty(t, got.stdout)
			case tc.format == "text":
				require.Contains(t, got.stdout, "(partial)")
				require.Contains(t, got.stdout, "ID: batch_kept\n")
			default:
				require.Equal(t, 1, strings.Count(got.stdout, "\n"))
				require.True(t, gjson.Valid(got.stdout))
				snapshot := gjson.Parse(got.stdout)
				require.Equal(t, "batch.list_snapshot", snapshot.Get("object").Str)
				require.Equal(t, gjson.False, snapshot.Get("complete").Type)
				require.JSONEq(t, `[{"id":"batch_kept"}]`, snapshot.Get("data").Raw)
			}
			require.Contains(t, got.stderr, tc.diagnostic)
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

func TestMainListRejectsInvalidUTF8BeforeUsingCursor(t *testing.T) {
	const bad = "{\"data\":[{\"id\":\"private-marker_\xff\"}],\"has_more\":true}"
	for _, tc := range []struct {
		name  string
		args  []string
		later bool
	}{
		{"first", []string{"files", "list", "--format", "jsonl"}, false},
		{"later", []string{"files", "list", "--format", "jsonl"}, true},
		{"projected", []string{"files", "list", "--transform", "id", "--raw-output"}, false},
		{"filtered", []string{"vector-stores", "list", "--name", "demo", "--format", "jsonl"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				requests.Add(1)
				after := r.URL.Query().Get("after")
				switch {
				case tc.later && after == "":
					io.WriteString(w, resourceFilePage([]string{"file_a"}, true))
				case after == "" || after == "file_a":
					io.WriteString(w, bad)
				default:
					io.WriteString(w, resourceFilePage(nil, false))
				}
			}))
			defer server.Close()
			got := runReadableCommand(t, server, tc.args...)
			require.Equal(t, 1, got.code)
			require.Contains(t, got.stderr, "invalid JSON list item")
			require.NotContains(t, got.stderr+got.stdout, "private-marker")
			if tc.later {
				require.Equal(t, int32(2), requests.Load())
				require.Contains(t, got.stdout, "file_a")
			} else {
				require.Equal(t, int32(1), requests.Load())
				require.Empty(t, got.stdout)
			}
		})
	}
}

func TestMainKeyInventoryRejectsInvalidUTF8BeforeUsingCursor(t *testing.T) {
	const damaged = "private-marker_\xff"
	const valid = "inventory_🗝"
	for _, resource := range keyInventoryResources {
		// Admin keys use the last record's ID. Project inventories use the
		// envelope's last_id, which can be malformed even with a valid row.
		bad := `{"data":[{"id":"` + damaged + `"}],"has_more":true}`
		if resource.project {
			bad = `{"data":[{"id":"private-marker"}],"last_id":"` + damaged + `","has_more":true}`
		}
		for _, stage := range []string{"first", "later"} {
			t.Run(resource.name+"/"+stage, func(t *testing.T) {
				var requests atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					requests.Add(1)
					after := r.URL.Query().Get("after")
					switch {
					case stage == "later" && after == "":
						io.WriteString(w, keyInventoryPage(`{"id":"`+valid+`"}`, valid, true))
					case after == "" || after == valid:
						io.WriteString(w, bad)
					default:
						io.WriteString(w, `{"data":[],"has_more":false}`)
					}
				}))
				defer server.Close()
				args := append([]string{"openai", "--format", "jsonl"}, resource.command(resource.routes[0], "list")...)
				got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
				require.Equal(t, 1, got.code)
				require.Contains(t, got.stderr, "invalid JSON list item")
				require.NotContains(t, got.stdout+got.stderr, "private-marker")
				if stage == "later" {
					require.Equal(t, int32(2), requests.Load())
					require.JSONEq(t, `{"id":"`+valid+`"}`, got.stdout)
				} else {
					require.Equal(t, int32(1), requests.Load())
					require.Empty(t, got.stdout)
				}
			})
		}
	}
}
