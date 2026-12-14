package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/goccy/go-yaml"
)

func TestInventoryProjects(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		p := r.Header.Get("OpenAI-Project")
		if r.Method != "GET" {
			t.Error("unexpected write")
		}
		if r.URL.Path == "/organization/projects" {
			if p != "" || r.Header.Get("Authorization") != "Bearer synthetic-scope-admin-key" || r.URL.Query().Get("include_archived") != "true" {
				t.Error("invalid discovery scope")
			}
			switch r.URL.Query().Get("after") {
			case "":
				// Only files are selected. Unrequested project fields must not block discovery.
				_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"organization.project","id":"proj_a","name":"private","status":"unknown"}],"has_more":true}`)
			case "proj_a":
				_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"organization.project","id":"proj_b"}],"has_more":false}`)
			default:
				t.Error("invalid cursor")
			}
			return
		}
		if r.URL.Path != "/files" || r.Header.Get("Authorization") != "Bearer synthetic-scope-api-key" {
			t.Error("invalid project credential or route")
		}
		switch p {
		case "proj_a":
			_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"file_1","object":"file","filename":"private","bytes":9007199254740993}],"has_more":false}`)
		case "proj_b":
			http.Error(w, "private", 403)
		default:
			t.Error("unexpected project")
		}
	}))
	defer server.Close()
	env := inventoryScopeEnv(server)
	for _, tc := range []struct {
		flags    []string
		requests int32
		code     int
	}{
		{[]string{"--all-projects"}, 4, 1},
		{[]string{"--projects", "proj_a,proj_b"}, 2, 1},
		{[]string{"--project-id", "proj_a"}, 1, 0},
	} {
		var previous any
		for _, format := range []string{"json", "yaml"} {
			calls.Store(0)
			result := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "inventory", "export", "--only", "files", "--format", format}, tc.flags...)...)
			assertInventoryScopeNoCredentials(t, result)
			if result.code != tc.code || calls.Load() != tc.requests || strings.Contains(result.stdout+result.stderr, "private") || !strings.Contains(result.stdout, "9007199254740993") {
				t.Fatalf("unexpected %s exit=%d calls=%d: %s %s", format, result.code, calls.Load(), result.stderr, result.stdout)
			}
			raw := []byte(result.stdout)
			if format == "yaml" {
				var err error
				raw, err = yaml.YAMLToJSON(raw)
				if err != nil {
					t.Fatal(err)
				}
			}
			var doc map[string]any
			decoder := json.NewDecoder(strings.NewReader(string(raw)))
			decoder.UseNumber()
			if err := decoder.Decode(&doc); err != nil {
				t.Fatal(err)
			}
			if format == "yaml" && !reflect.DeepEqual(previous, doc) {
				t.Fatalf("YAML differs from JSON for %v", tc.flags)
			}
			previous = doc
			if tc.code != 0 {
				projects := doc["projects"].([]any)
				if doc["complete"] != false || len(projects) != 2 || projects[0].(map[string]any)["complete"] != true || projects[1].(map[string]any)["complete"] != false || !strings.Contains(result.stdout, "permission_denied") {
					t.Fatal("lost partial coverage")
				}
			} else if doc["projects"] != nil || doc["complete"] != true {
				t.Fatal("single-project shape changed")
			}
		}
	}
	calls.Store(0)
	view := runMainDispatchWithEnv(t, "bash", env, "openai", "inventory", "--projects", "proj_a", "--projects", "proj_b", "--only", "files")
	assertInventoryScopeNoCredentials(t, view)
	if view.code != 1 || calls.Load() != 2 || strings.Contains(view.stdout+view.stderr, "private") ||
		!strings.Contains(view.stdout, "proj_a             1\nproj_b       Unknown\n  Files   permission denied, HTTP 403") ||
		strings.Count(view.stdout, "inventory export") != 1 || !strings.Contains(view.stdout, "inventory export --projects proj_a,proj_b --only files") {
		t.Fatalf("partial inventory lost the project or export scope: %s", view.stdout)
	}
	calls.Store(0)
	for _, args := range [][]string{{"--project-id", "proj_a", "--all-projects"}, {"--projects", "proj_a,proj_a"}, {"--projects", "proj_a,../proj_b"}, {"--projects", "proj_a", "--all-projects"}, {"--project", "proj_a", "--all-projects"}} {
		result := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "inventory", "export"}, args...)...)
		if result.code == 0 || calls.Load() != 0 {
			t.Fatal("unsafe selection accepted")
		}
	}
}

func TestInventoryIncompleteProjectDiscovery(t *testing.T) {
	for _, body := range []string{
		`{"object":"list","data":[{"object":"organization.project","id":"proj_a/../b"}],"has_more":false}`,
		`{"object":"list","data":[{"object":"organization.project","id":"proj_a","status":"unknown"}],"has_more":false}`,
		`{"object":"list","data":[{"object":"organization.project","id":"proj_a","created_at":-1}],"has_more":false}`,
		`{"object":"list","data":[],"has_more":true}`,
		"denied",
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/organization/projects" {
				t.Error("invalid project reached second request")
			}
			if body == "denied" {
				w.WriteHeader(403)
			}
			_, _ = io.WriteString(w, body)
		}))
		result := runMainDispatchWithEnv(t, "bash", inventoryScopeEnv(server), "openai", "inventory", "export", "--all-projects", "--format", "yaml")
		server.Close()
		var out struct {
			Complete  bool  `yaml:"complete"`
			Projects  []any `yaml:"projects"`
			Discovery struct {
				Status string `yaml:"status"`
			} `yaml:"discovery"`
		}
		if err := yaml.Unmarshal([]byte(result.stdout), &out); err != nil || result.code == 0 || out.Complete || out.Projects == nil || len(out.Projects) != 0 || out.Discovery.Status == "" {
			t.Fatalf("unexpected result: %s %v", result.stdout, err)
		}
	}
}

func TestInventoryReusesListedProjects(t *testing.T) {
	var pageCalls, childCalls, detailCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer synthetic-scope-admin-key" {
			t.Error("unexpected method or credential")
		}
		if r.URL.Path == "/organization/projects" {
			pageCalls.Add(1)
			if r.Header.Get("OpenAI-Project") != "" || r.URL.Query().Get("include_archived") != "true" {
				t.Error("unexpected discovery scope")
			}
			switch r.URL.Query().Get("after") {
			case "":
				io.WriteString(w, `{"object":"list","data":[{"object":"organization.project","id":"proj_a","name":"private","status":null,"created_at":42,"archived_at":null}],"has_more":true}`)
			case "proj_a":
				io.WriteString(w, `{"object":"list","data":[{"object":"organization.project","id":"proj_b","status":"archived","created_at":43,"archived_at":51,"external_key_id":"private"}],"has_more":false}`)
			default:
				t.Error("unexpected discovery cursor")
			}
			return
		}
		if strings.HasSuffix(r.URL.Path, "/users") {
			childCalls.Add(1)
			if r.URL.Path != "/organization/projects/"+r.Header.Get("OpenAI-Project")+"/users" {
				t.Error("incorrect membership scope")
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		detailCalls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	run := func(args ...string) (string, int) {
		pageCalls.Store(0)
		childCalls.Store(0)
		detailCalls.Store(0)
		r := runMainDispatchWithEnv(t, "bash", inventoryScopeEnv(server), append([]string{"openai", "inventory"}, args...)...)
		assertInventoryScopeNoCredentials(t, r)
		if strings.Contains(r.stdout+r.stderr, "private") {
			t.Fatal("exported unapproved fields")
		}
		return r.stdout, r.code
	}
	for _, format := range []string{"json", "yaml"} {
		text, code := run("export", "--all-projects", "--only", "project", "--format", format)
		if code != 0 || pageCalls.Load() != 2 || detailCalls.Load() != 0 || childCalls.Load() != 0 {
			t.Fatalf("%s exit %d, pages %d, redundant details %d", format, code, pageCalls.Load(), detailCalls.Load())
		}
		raw := []byte(text)
		if format == "yaml" {
			var err error
			if raw, err = yaml.YAMLToJSON(raw); err != nil {
				t.Fatal(err)
			}
		}
		var doc struct {
			Complete bool
			Projects []struct {
				Families []struct {
					Name     string
					Complete bool
					Pages    int
					Items    []map[string]any
				}
			}
		}
		if err := json.Unmarshal(raw, &doc); err != nil || !doc.Complete || len(doc.Projects) != 2 {
			t.Fatalf("incomplete %s discovery", format)
		}
		want := []map[string]any{
			{"object": "organization.project", "id": "proj_a", "status": nil, "created_at": float64(42), "archived_at": nil},
			{"object": "organization.project", "id": "proj_b", "status": "archived", "created_at": float64(43), "archived_at": float64(51)},
		}
		for n, project := range doc.Projects {
			got := project.Families[0]
			if got.Name != "project" || !got.Complete || got.Pages != 1 || len(got.Items) != 1 || !reflect.DeepEqual(got.Items[0], want[n]) {
				t.Fatalf("wrong project projection in %s: %+v", format, got)
			}
		}
	}
	out, code := run("--all-projects", "--only", "project")
	if code != 0 || pageCalls.Load() != 2 || detailCalls.Load() != 0 || !strings.HasPrefix(out, "Project ID   Status\nproj_a       Unknown\nproj_b       Archived\n") ||
		!strings.Contains(out, "2 visible  ·  1 archived  ·  1 unknown") {
		t.Fatalf("lost project status or totals: %s", out)
	}
	out, code = run("--all-projects", "--only", "project,users")
	if code == 0 || childCalls.Load() != 2 || detailCalls.Load() != 0 || strings.Count(out, "HTTP 403") != 2 || !strings.Contains(out, "proj_b       Archived   Unknown") {
		t.Fatalf("lost membership failure or listed metadata: %s", out)
	}
	if strings.Count(out, "inventory export") != 1 || !strings.Contains(out, "inventory export --all-projects --only project,users") {
		t.Fatalf("export hint lost organization scope: %s", out)
	}
	out, code = run("export", "--projects", "proj_b", "--only", "project")
	if code == 0 || pageCalls.Load() != 0 || detailCalls.Load() != 1 || !strings.Contains(out, "permission_denied") {
		t.Fatal("explicit selection must respect its own permission failure")
	}
}
