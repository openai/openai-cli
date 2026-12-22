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

func TestMainVectorStoreDuplicate(t *testing.T) {
	const source = `{"id":"vs_source","name":"Docs","status":"completed","file_counts":{"completed":1,"total":1},"metadata":{}}`
	const target = `{"id":"vs_copy","name":"Copy","status":"completed","file_counts":{"completed":0,"total":0},"metadata":{}}`
	const file = `{"id":"file-a","vector_store_id":"vs_source","status":"completed","attributes":{},"chunking_strategy":{"type":"static","static":{"max_chunk_size_tokens":800,"chunk_overlap_tokens":100}}}`
	for _, tc := range []struct {
		name                          string
		options, source               []string
		failBatch, renamed            bool
		redirectCreate, redirectBatch int
		want                          string
	}{
		{name: "ID", source: []string{"vs_source"}, want: "Created vs_copy. Check indexing with openai vector-stores files list vs_copy.\n"},
		{name: "name", options: []string{"--format", "json"}, source: []string{"--store-name", "Docs"}, want: target},
		{name: "extract", options: []string{"--transform", "id", "--raw-output"}, source: []string{"--vector-store-id", "vs_source"}, want: "vs_copy\n"},
		{name: "create redirect", source: []string{"vs_source"}, redirectCreate: http.StatusTemporaryRedirect},
		{name: "create read redirect", source: []string{"--store-name", "Docs"}, redirectCreate: http.StatusSeeOther},
		{name: "batch redirect", source: []string{"vs_source"}, redirectBatch: http.StatusPermanentRedirect},
		{name: "changed source", source: []string{"--store-name", "Docs"}, renamed: true},
		{name: "partial", source: []string{"--store-name", "Docs"}, failBatch: true},
		{name: "partial JSON", options: []string{"--format-error", "json"}, source: []string{"vs_source"}, failBatch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var writes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "proj_demo", r.Header.Get("OpenAI-Project"))
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /vector_stores":
					_, _ = io.WriteString(w, `{"data":[`+source+`],"has_more":false}`)
				case "GET /vector_stores/vs_source":
					if tc.renamed {
						_, _ = io.WriteString(w, `{"id":"vs_source","name":"Different","status":"completed","file_counts":{"completed":1,"total":1},"metadata":{}}`)
						return
					}
					_, _ = io.WriteString(w, source)
				case "GET /vector_stores/vs_source/files":
					_, _ = io.WriteString(w, `{"data":[`+file+`],"has_more":false}`)
				case "POST /vector_stores":
					assert.EqualValues(t, 1, writes.Add(1))
					body, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"name":"Copy","metadata":{}}`, string(body))
					if tc.redirectCreate != 0 {
						http.Redirect(w, r, "/vector_stores/vs_copy", tc.redirectCreate)
						return
					}
					_, _ = io.WriteString(w, target)
				case "POST /vector_stores/vs_copy/file_batches":
					assert.EqualValues(t, 2, writes.Add(1))
					if tc.redirectBatch != 0 {
						http.Redirect(w, r, "/vector_stores/vs_other/file_batches", tc.redirectBatch)
						return
					}
					if tc.failBatch {
						w.WriteHeader(400)
						_, _ = io.WriteString(w, `{"error":{"message":"private failure detail"}}`)
						return
					}
					_, _ = io.WriteString(w, `{"id":"vsfb_one","vector_store_id":"vs_copy","status":"in_progress","file_counts":{"total":1,"completed":0,"failed":0,"cancelled":0,"in_progress":1}}`)
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer server.Close()
			args := append(tc.options, "--project", "proj_demo", "vector-stores", "duplicate")
			args = append(args, tc.source...)
			got := runVectorStoreCommand(t, server, nil, append(args, "--name", "Copy", "--yes")...)
			if tc.renamed {
				require.NotZero(t, got.code)
				assert.Contains(t, got.stderr, "name changed")
				assert.Zero(t, writes.Load())
				return
			}
			if tc.redirectCreate != 0 {
				require.EqualValues(t, 1, writes.Load())
				require.NotZero(t, got.code)
				assert.Empty(t, got.stdout)
				assert.Contains(t, got.stderr, "Store creation was not confirmed")
				return
			}
			require.EqualValues(t, 2, writes.Load(), "%+v", got)
			if tc.failBatch || tc.redirectBatch != 0 {
				require.NotZero(t, got.code)
				assert.Empty(t, got.stdout)
				assert.Contains(t, got.stderr, "vs_copy")
				assert.Contains(t, got.stderr, "before retrying")
				assert.NotContains(t, got.stderr, "private failure detail")
				if len(tc.options) > 0 {
					assert.True(t, json.Valid([]byte(got.stderr)), got.stderr)
				}
				return
			}
			require.Zero(t, got.code, "%+v", got)
			assert.Empty(t, got.stderr)
			if tc.want == target {
				assert.JSONEq(t, target, got.stdout)
			} else {
				assert.Equal(t, tc.want, got.stdout)
			}
		})
	}
}

func TestMainVectorStoreDuplicateRejectsConflictsBeforeLookup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request to %s", r.URL.Path)
		w.WriteHeader(400)
	}))
	defer server.Close()
	for _, tc := range []struct {
		name  string
		args  []string
		input string
	}{
		{"missing confirmation", []string{"--name", "New"}, ""},
		{"missing name", []string{"--yes"}, ""},
		{"two sources", []string{"vs_second", "--name", "New", "--yes"}, ""},
		{"piped ID", []string{"--name", "New", "--yes"}, `{"vector_store_id":"vs_second"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdin *os.File
			if tc.input != "" {
				stdin = shellFileInput(t, []byte(tc.input))
			}
			got := runVectorStoreCommand(t, server, stdin, append([]string{"vector-stores", "duplicate", "--store-name", "Docs"}, tc.args...)...)
			require.NotZero(t, got.code)
			assert.Empty(t, got.stdout)
			assert.NotEmpty(t, got.stderr)
		})
	}
}
