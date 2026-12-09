package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainVectorStoreNames(t *testing.T) {
	const first = `{"id":"vs_first","object":"vector_store","name":"Support"}`
	const second = `{"id":"vs_next","object":"vector_store","name":"Support docs","future_field":true}`
	const page1 = `{"object":"list","data":[` + first + `],"last_id":"vs_first","has_more":true}`
	const page2 = `{"object":"list","data":[` + second + `],"last_id":"vs_next","has_more":false}`
	const path = "/vector_stores/vs_next"
	for _, tt := range []struct {
		name                                        string
		args                                        []string
		input, method, target, body, response, want string
	}{
		{name: "exact name on second page", args: []string{"retrieve", "--name", "Support docs"}, method: "GET", target: path, response: second, want: second},
		{name: "piped search", args: []string{"search", "--name", "Support docs"}, input: `{"query":"returns"}`, method: "POST", target: path + "/search", body: `{"query":"returns"}`, response: vectorStoreEmptySearch, want: "[]"},
		{name: "rename", args: []string{"update", "--store-name", "Support docs", "--name", "audio"}, method: "POST", target: path, body: `{"name":"audio"}`, response: second, want: second},
		{name: "files", args: []string{"files", "list", "--name", "Support docs", "--filter", "completed"}, method: "GET", target: path + "/files", response: `{"data":[],"has_more":false}`, want: "[]"},
		{name: "batch", args: []string{"file-batches", "retrieve", "--store-name", "Support docs", "--batch-id", "vsfb_one"}, method: "GET", target: path + "/file_batches/vsfb_one", response: `{"id":"vsfb_one"}`, want: `{"id":"vsfb_one"}`},
		{name: "filtered list", args: []string{"list", "--name", "Support docs", "--max-items", "1"}, want: "[" + second + "]"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				assert.Equal(t, "proj_demo", r.Header.Get("OpenAI-Project"))
				assert.Equal(t, "test", r.Header.Get("X-Synthetic"))
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				if r.URL.Path == "/vector_stores" {
					assert.Equal(t, "GET", r.Method)
					assert.Empty(t, body)
					assert.Empty(t, r.URL.Query().Get("filter"))
					assert.Empty(t, r.URL.Query().Get("name"))
					if r.URL.Query().Get("after") == "" {
						_, _ = io.WriteString(w, page1)
						return
					}
					assert.Equal(t, "vs_first", r.URL.Query().Get("after"))
					_, _ = io.WriteString(w, page2)
					return
				}
				assert.Equal(t, tt.method, r.Method)
				assert.Equal(t, tt.target, r.URL.Path)
				if tt.body != "" {
					assert.JSONEq(t, tt.body, string(body))
				} else {
					assert.Empty(t, body)
				}
				_, _ = io.WriteString(w, tt.response)
			}))
			defer server.Close()
			var in *os.File
			if tt.input != "" {
				in = shellFileInput(t, []byte(tt.input))
			}
			args := append([]string{"--project", "proj_demo", "-H", "X-Synthetic: test", "--format", "json", "vector-stores"}, tt.args...)
			got := runVectorStoreCommand(t, server, in, args...)
			require.Zero(t, got.code, "%+v", got)
			assert.Empty(t, got.stderr)
			assert.JSONEq(t, tt.want, got.stdout)
			if tt.target == "" {
				assert.EqualValues(t, 2, calls.Load())
			} else {
				assert.EqualValues(t, 3, calls.Load())
			}
		})
	}
}

func TestMainVectorStoreNameFailures(t *testing.T) {
	for _, tt := range []struct {
		name  string
		args  []string
		input string
		pages int32
	}{
		{"ambiguous", []string{"update", "--store-name", "Docs", "--name", "archive"}, "", 2},
		{"no exact match", []string{"delete", "--name", "docs"}, "", 2},
		{"both selectors", []string{"retrieve", "--name", "Docs", "--vector-store-id", "vs_other"}, "", 0},
		{"positional conflict", []string{"retrieve", "vs_other", "--name", "Docs"}, "", 0},
		{"pipe conflict", []string{"retrieve", "--name", "Docs"}, `{"vector_store_id":"vs_other"}`, 0},
		{"missing query", []string{"search", "--name", "Docs"}, "", 0},
		{"repeated selector", []string{"retrieve", "--name", "Docs", "--store-name", "other"}, "", 0},
		{"empty", []string{"retrieve", "--name", ""}, "", 0},
		{"raw page", []string{"list", "--name", "Docs", "--format", "raw"}, "", 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "GET", r.Method)
				assert.Equal(t, "/vector_stores", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					_, _ = io.WriteString(w, `{"data":[{"id":"vs_one","name":"Docs"}],"has_more":true}`)
					return
				}
				_, _ = io.WriteString(w, `{"data":[{"id":"vs_two","name":"Docs"}],"has_more":false}`)
			}))
			defer server.Close()
			var in *os.File
			if tt.input != "" {
				in = shellFileInput(t, []byte(tt.input))
			}
			got := runVectorStoreCommand(t, server, in, append([]string{"--format-error", "json", "vector-stores"}, tt.args...)...)
			require.NotZero(t, got.code, "%+v", got)
			assert.Empty(t, got.stdout)
			assert.True(t, json.Valid([]byte(got.stderr)), got.stderr)
			assert.Equal(t, tt.pages, calls.Load())
		})
	}
}
