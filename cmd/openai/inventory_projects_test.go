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
				_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"organization.project","id":"proj_a","name":"private"}],"has_more":true}`)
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
	for _, args := range [][]string{{"--project-id", "proj_a", "--all-projects"}, {"--projects", "proj_a,proj_a"}, {"--projects", "proj_a,../proj_b"}, {"--projects", "proj_a", "--all-projects"}, {"--project", "proj_a", "--all-projects"}} {
		result := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "inventory", "export"}, args...)...)
		if result.code == 0 || calls.Load() != 0 {
			t.Fatal("unsafe selection accepted")
		}
	}
}

func TestInventoryIncompleteProjectDiscovery(t *testing.T) {
	for _, body := range []string{`{"object":"list","data":[{"object":"organization.project","id":"proj_a/../b"}],"has_more":false}`, `{"object":"list","data":[],"has_more":true}`, "denied"} {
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
