package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInventoryVectorFilesOptIn(t *testing.T) {
	for _, tc := range []struct {
		name             string
		families         []string
		child, wantError bool
	}{
		{"default", nil, false, true},
		{"parent", []string{"vector_stores"}, false, false},
		{"child", []string{"vector_store_files"}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			root := inventoryTestRoot(t, &out)
			parentCalls, childCalls := 0, 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("OpenAI-Project") != "proj_synthetic" {
					t.Error("unexpected method or project")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/vector_stores":
					parentCalls++
					if r.Header.Get("Authorization") != "Bearer synthetic-api-credential" {
						t.Error("wrong parent credential")
					}
					io.WriteString(w, `{"object":"list","data":[{"object":"vector_store","id":"vs_a"}],"has_more":false}`)
				case "/v1/vector_stores/vs_a/files":
					childCalls++
					if r.Header.Get("Authorization") != "Bearer synthetic-api-credential" || r.URL.Query().Get("after") != "" {
						t.Error("wrong child credential or cursor")
					}
					io.WriteString(w, `{"object":"list","data":[{"object":"vector_store.file","id":"file_a","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed","attributes":{"note":"fixture-private"}}],"has_more":false}`)
				default:
					http.Error(w, "fixture-private", http.StatusForbidden)
				}
			}))
			defer server.Close()
			args := []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic"}
			for _, f := range tc.families {
				args = append(args, "--family", f)
			}
			err := root.Run(t.Context(), args)
			if (err != nil) != tc.wantError {
				t.Fatalf("unexpected error: %v", err)
			}
			if parentCalls != 1 || childCalls != btoi(tc.child) {
				t.Fatalf("parent=%d child=%d", parentCalls, childCalls)
			}
			var report struct {
				Complete bool     `json:"complete"`
				Omitted  []string `json:"omitted_families"`
				Families []struct {
					Name            string           `json:"name"`
					Selected        bool             `json:"selected"`
					Dependency      bool             `json:"dependency"`
					Complete        bool             `json:"complete"`
					Items           []map[string]any `json:"items"`
					ParentDiscovery *struct {
						Complete bool `json:"complete"`
					} `json:"parent_discovery"`
					Parents *[]struct {
						ID       string `json:"id"`
						Complete bool   `json:"complete"`
					} `json:"parents"`
				} `json:"families"`
			}
			if err := json.Unmarshal(out.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(out.String(), "fixture-private") || strings.Contains(out.String(), "synthetic-api-credential") {
				t.Fatal("private fixture value reached report")
			}
			omitted := false
			for _, name := range report.Omitted {
				if name == "vector_store_files" {
					omitted = true
				}
			}
			var parentFound, childFound bool
			for _, f := range report.Families {
				if f.Name == "vector_stores" {
					parentFound = true
					if !f.Selected || !f.Complete || f.Dependency != tc.child {
						t.Fatalf("parent coverage: %#v", f)
					}
				}
				if f.Name == "vector_store_files" {
					childFound = true
					if !f.Selected || !f.Complete || len(f.Items) != 1 || f.ParentDiscovery == nil || !f.ParentDiscovery.Complete || f.Parents == nil || len(*f.Parents) != 1 || !(*f.Parents)[0].Complete || (*f.Parents)[0].ID != "vs_a" {
						t.Fatalf("child coverage: %#v", f)
					}
				}
			}
			if !parentFound || childFound != tc.child || omitted == tc.child {
				t.Fatalf("coverage child=%t omitted=%t", childFound, omitted)
			}
		})
	}
}

func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}
func TestInventoryVectorFilesPartialRead(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	calls := make(chan string, 16)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.Header.Get("Authorization") != "Bearer synthetic-api-credential" {
			t.Error("unexpected method, project or credential")
		}
		cursor := r.URL.Query().Get("after")
		select {
		case calls <- r.URL.Path + "|" + cursor:
		default:
			t.Error("too many requests")
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/vector_stores" && cursor == "":
			io.WriteString(w, `{"object":"list","data":[{"object":"vector_store","id":"vs_a"},{"object":"vector_store","id":"vs_b"}],"has_more":false}`)
		case r.URL.Path == "/v1/vector_stores/vs_a/files" && cursor == "":
			io.WriteString(w, `{"object":"list","data":[{"object":"vector_store.file","id":"file_a","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":true,"last_id":"file_a"}`)
		case r.URL.Path == "/v1/vector_stores/vs_a/files" && cursor == "file_a":
			io.WriteString(w, `{"object":"list","data":[{"object":"vector_store.file","id":"file_b","vector_store_id":"vs_a","usage_bytes":3,"created_at":2,"status":"in_progress"}],"has_more":false}`)
		case r.URL.Path == "/v1/vector_stores/vs_b/files" && cursor == "":
			http.Error(w, "fixture-private-body", http.StatusForbidden)
		default:
			t.Error("unexpected route or cursor")
			http.Error(w, "fixture-private-body", http.StatusInternalServerError)
		}
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "vector_store_files"})
	if err == nil {
		t.Fatal("partial inventory succeeded")
	}
	want := []string{"/v1/vector_stores|", "/v1/vector_stores/vs_a/files|", "/v1/vector_stores/vs_a/files|file_a", "/v1/vector_stores/vs_b/files|"}
	if len(calls) != len(want) {
		t.Fatalf("requests=%d want=%d", len(calls), len(want))
	}
	for _, expected := range want {
		if got := <-calls; got != expected {
			t.Fatalf("request %q want %q", got, expected)
		}
	}
	var report struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name        string           `json:"name"`
			Complete    bool             `json:"complete"`
			Status      string           `json:"status"`
			Items       []map[string]any `json:"items"`
			Unattempted *int             `json:"unattempted_parents"`
			Parents     *[]struct {
				ID         string `json:"id"`
				Complete   bool   `json:"complete"`
				Status     string `json:"status"`
				Pages      int    `json:"pages"`
				HTTPStatus int    `json:"http_status"`
			} `json:"parents"`
		} `json:"families"`
	}
	if json.Unmarshal(out.Bytes(), &report) != nil || report.Complete {
		t.Fatal("missing incomplete report")
	}
	found := false
	for _, f := range report.Families {
		if f.Name != "vector_store_files" {
			continue
		}
		found = true
		if f.Complete || f.Status != "incomplete" || len(f.Items) != 2 || f.Unattempted == nil || *f.Unattempted != 0 || f.Parents == nil || len(*f.Parents) != 2 {
			t.Fatalf("unexpected child coverage: %#v", f)
		}
		a, b := (*f.Parents)[0], (*f.Parents)[1]
		if a.ID != "vs_a" || !a.Complete || a.Pages != 2 || b.ID != "vs_b" || b.Complete || b.Status != "permission_denied" || b.HTTPStatus != 403 {
			t.Fatalf("unexpected parent coverage: %#v", f.Parents)
		}
	}
	if !found || strings.Contains(out.String(), "fixture-private-body") || strings.Contains(out.String(), "synthetic-api-credential") {
		t.Fatal("missing child coverage or private value")
	}
	out.Reset()
	root = inventoryTestRoot(t, &out)
	err = root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "--format", "text", "inventory", "--project-id", "proj_synthetic", "--family", "vector_store_files"})
	if err == nil || len(calls) != len(want) {
		t.Fatal("partial text inventory did not return an error and expected request count")
	}
	for _, s := range []string{"1 of 2 checks complete", "Vector store files   2 found so far", "Store discovery: complete", "File checks complete for 1 of 2 known stores.", "Check API key permissions", "inventory export --project-id proj_synthetic --family vector_store_files"} {
		if !strings.Contains(out.String(), s) {
			t.Errorf("text summary missing %q", s)
		}
	}
	for _, s := range []string{"vs_a", "vs_b", "fixture-private-body", "synthetic-api-credential"} {
		if strings.Contains(out.String(), s) {
			t.Error("sensitive fixture reached text summary")
		}
	}
}

func TestInventoryVectorFilesTextDiscovery(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr bool
	}{
		{"empty", 200, `{"object":"list","data":[],"has_more":false}`, false},
		{"denied", 403, "fixture-private-body", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			root := inventoryTestRoot(t, &out)
			calls := make(chan string, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case calls <- r.URL.Path:
				default:
					t.Error("too many requests")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "--format", "text", "inventory", "--project-id", "proj_synthetic", "--family", "vector_store_files"})
			if (err != nil) != tc.wantErr || len(calls) != 1 {
				t.Fatal("unexpected outcome or request count")
			}
			if <-calls != "/v1/vector_stores" {
				t.Fatal("unexpected child request")
			}
			want := []string{"2 of 2 checks complete", "Vector stores           0", "Vector store files      0"}
			if tc.wantErr {
				want = []string{"0 of 2 checks complete", "Vector stores   Unknown (permission denied, HTTP 403)", "Vector store files   Unknown", "Store discovery: permission denied"}
			}
			for _, fragment := range want {
				if !strings.Contains(out.String(), fragment) {
					t.Errorf("missing %q in %q", fragment, out.String())
				}
			}
			if strings.Contains(out.String(), "fixture-private-body") {
				t.Fatal("incorrect discovery summary or private value")
			}
		})
	}
}
