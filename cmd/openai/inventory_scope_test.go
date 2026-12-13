package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// These tests exercise scope resolution through production assembly, including
// global flags and environment headers, rather than only the inventory engine.
func TestInventoryScopeRejectsConflictingContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{"root flag", []string{"--project", "proj_other"}, nil},
		{"environment", nil, []string{"OPENAI_PROJECT_ID=proj_other"}},
		{"literal header wins", []string{"--project", "proj_scope", "--header", "OpenAI-Project: proj_other"}, nil},
		{"inherited header", nil, []string{"OPENAI_CUSTOM_HEADERS=OpenAI-Project: proj_other"}},
		{"authorization header", []string{"--header", "Authorization: Bearer synthetic-scope-override"}, nil},
		{"inherited authorization", nil, []string{"OPENAI_CUSTOM_HEADERS=Authorization: Bearer synthetic-scope-override"}},
		{"method override flag", []string{"--header", "X-HTTP-Method-Override: POST"}, nil},
		{"method override env", nil, []string{"OPENAI_CUSTOM_HEADERS=x-http-method-override: POST"}},
		{"underscore method flag", []string{"--header", "X_HTTP_METHOD_OVERRIDE: POST"}, nil},
		{"underscore method env", nil, []string{"OPENAI_CUSTOM_HEADERS=X_HTTP_METHOD_OVERRIDE: POST"}},
		{"http method flag", []string{"--header", "X-HTTP-Method: POST"}, nil},
		{"http method env", nil, []string{"OPENAI_CUSTOM_HEADERS=X-HTTP-METHOD: POST"}},
		{"method flag", []string{"--header", "X-Method-Override: POST"}, nil},
		{"method env", nil, []string{"OPENAI_CUSTOM_HEADERS=X-Method-Override: POST"}},
		{"original url flag", []string{"--header", "X-Original-URL: /synthetic"}, nil},
		{"original url env", nil, []string{"OPENAI_CUSTOM_HEADERS=x-original-url: /synthetic"}},
		{"rewrite url flag", []string{"--header", "X-Rewrite-URL: /synthetic"}, nil},
		{"rewrite url env", nil, []string{"OPENAI_CUSTOM_HEADERS=X-Rewrite-URL: /synthetic"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
			}))
			defer server.Close()
			env := append(inventoryScopeEnv(server), tc.env...)
			args := append([]string{"openai"}, tc.args...)
			args = append(args, "inventory", "export", "--project-id", "proj_scope", "--family", "files")
			result := runMainDispatchWithEnv(t, "bash", env, args...)
			if result.code == 0 || calls.Load() != 0 {
				t.Fatalf("expected rejection before requests: exit=%d calls=%d", result.code, calls.Load())
			}
			assertInventoryScopeNoCredentials(t, result)
		})
	}
}

func TestInventoryScopeUsesResolvedProjectAndSeparateCredentials(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{"explicit selector", nil, nil},
		{"matching environment", nil, []string{"OPENAI_PROJECT_ID=proj_scope"}},
		{"harmless header", []string{"--header", "X-Correlation-ID: synthetic"}, nil},
		{"literal header wins", []string{"--project", "proj_other", "--header", "OpenAI-Project: proj_scope"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			seen := make(map[string]int)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				seen[r.URL.Path]++
				mu.Unlock()
				if r.Method != http.MethodGet || r.Header.Get("OpenAI-Project") != "proj_scope" {
					t.Error("inventory must use GET and the selected project on every request")
				}
				var credential string
				switch r.URL.Path {
				case "/files":
					credential = "synthetic-scope-api-key"
				case "/organization/projects/proj_scope/rate_limits":
					credential = "synthetic-scope-admin-key"
				default:
					t.Error("unexpected inventory route")
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if r.Header.Get("Authorization") != "Bearer "+credential {
					t.Error("incorrect credential class for inventory route")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
			}))
			defer server.Close()
			args := append([]string{"openai"}, tc.args...)
			args = append(args, "inventory", "export", "--project-id", "proj_scope", "--family", "files", "--family", "rate_limits")
			result := runMainDispatchWithEnv(t, "bash", append(inventoryScopeEnv(server), tc.env...), args...)
			if result.code != 0 {
				t.Fatalf("inventory export failed: exit=%d", result.code)
			}
			var report struct {
				Complete bool `json:"complete"`
			}
			decoder := json.NewDecoder(strings.NewReader(result.stdout))
			if err := decoder.Decode(&report); err != nil || !report.Complete {
				t.Fatal("expected complete JSON inventory report")
			}
			var extra any
			if err := decoder.Decode(&extra); err != io.EOF {
				t.Fatal("export must contain exactly one JSON document")
			}
			mu.Lock()
			if len(seen) != 2 || seen["/files"] != 1 || seen["/organization/projects/proj_scope/rate_limits"] != 1 {
				t.Error("expected exactly one request per selected family")
			}
			mu.Unlock()
			assertInventoryScopeNoCredentials(t, result)
		})
	}
}

func inventoryScopeEnv(server *httptest.Server) []string {
	return []string{
		"OPENAI_BASE_URL=" + server.URL,
		"OPENAI_API_KEY=synthetic-scope-api-key",
		"OPENAI_ADMIN_KEY=synthetic-scope-admin-key",
		"NO_COLOR=1",
		"FORCE_COLOR=0",
	}
}

func assertInventoryScopeNoCredentials(t *testing.T, result mainDispatchResult) {
	t.Helper()
	for _, forbidden := range []string{"synthetic-scope-api-key", "synthetic-scope-admin-key", "synthetic-scope-override"} {
		if strings.Contains(result.stdout+result.stderr, forbidden) {
			t.Error("credential material appeared in process output")
		}
	}
}
func TestInventoryUnknownOperandNeverRequests(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	for _, sub := range []string{"", "export"} {
		t.Run("command_"+sub, func(t *testing.T) {
			args := []string{"openai", "--format-error=json", "inventory"}
			if sub != "" {
				args = append(args, sub)
			}
			args = append(args, "--project-id", "proj_scope", "--family", "files", "synthetic-private-operand")
			result := runMainDispatchWithEnv(t, "bash", inventoryScopeEnv(server), args...)
			if result.code != 1 || result.stdout != "" || !json.Valid([]byte(result.stderr)) || !strings.Contains(result.stderr, "Inventory takes no positional arguments.") || strings.Contains(result.stderr, "synthetic-private-operand") {
				t.Fatalf("unexpected operand result: exit=%d stdout=%q stderr=%q", result.code, result.stdout, result.stderr)
			}
			assertInventoryScopeNoCredentials(t, result)
		})
	}
	if calls.Load() != 0 {
		t.Fatalf("unexpected requests: %d", calls.Load())
	}
}

func TestInventoryExportScopeAndHelp(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	env := inventoryScopeEnv(server)
	for _, args := range [][]string{
		{"openai", "inventory", "--family", "files", "export", "--project-id", "proj_scope"},
		{"openai", "inventory", "--project-id", "proj_other", "export", "--project-id", "proj_scope", "--family", "files"},
	} {
		got := runMainDispatchWithEnv(t, "bash", env, args...)
		if got.code == 0 || calls.Load() != 0 || !strings.Contains(got.stderr, "after export") {
			t.Errorf("misplaced selector: exit=%d requests=%d stderr=%q", got.code, calls.Load(), got.stderr)
		}
	}
	help := runMainDispatchWithEnv(t, "bash", env, "openai", "inventory", "export", "--help")
	if help.code != 0 || !strings.Contains(help.stdout, "inventory export --project-id proj_example --family files") {
		t.Error("export help must demonstrate a scoped JSON export")
	}
}
