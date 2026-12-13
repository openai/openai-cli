package app

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

func TestInventoryVectorParentPathBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		valid    bool
	}{
		{"dot", ".", false},
		{"dotdot", "..", false},
		{"ordinary-dotted-id", "vs.name", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			root := inventoryTestRoot(t, &out)
			var mu sync.Mutex
			var paths []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				paths = append(paths, r.URL.Path)
				mu.Unlock()
				if r.Method != http.MethodGet || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.Header.Get("Authorization") != "Bearer synthetic-api-credential" {
					t.Error("unexpected method, project or credential")
				}
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v1/vector_stores" {
					fmt.Fprintf(w, `{"object":"list","data":[{"object":"vector_store","id":%q}],"has_more":false}`, tc.id)
					return
				}
				if tc.valid && r.URL.Path == "/v1/vector_stores/vs.name/files" {
					io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
					return
				}
				http.Error(w, "fixture-private", http.StatusForbidden)
			}))
			defer server.Close()
			args := []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "vector_store_files"}
			err := root.Run(t.Context(), args)
			mu.Lock()
			got := append([]string(nil), paths...)
			mu.Unlock()
			if tc.valid {
				if err != nil || len(got) != 2 || got[1] != "/v1/vector_stores/vs.name/files" {
					t.Fatalf("ordinary parent: err=%v paths=%v", err, got)
				}
			} else if err == nil || len(got) != 1 || got[0] != "/v1/vector_stores" {
				t.Fatalf("unsafe parent must not cause child read: err=%v paths=%v", err, got)
			}
			var report struct {
				Complete bool `json:"complete"`
			}
			if e := json.Unmarshal(out.Bytes(), &report); e != nil {
				t.Fatalf("invalid report: %v", e)
			}
			if report.Complete != tc.valid {
				t.Fatalf("unexpected completeness: %v", report.Complete)
			}
		})
	}
}
