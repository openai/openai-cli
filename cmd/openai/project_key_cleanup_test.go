package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cleanupFixture(id, used string) string {
	return fmt.Sprintf(`{"id":%q,"object":"organization.project.api_key","created_at":100,"last_used_at":%s,"redacted_value":"sensitive-fixture-marker"}`, id, used)
}

func TestMainProjectKeyCleanupInventory(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "/organization/projects/proj_example/api_keys", r.URL.Path)
		assert.Equal(t, "any", r.URL.Query().Get("owner_project_access"))
		w.Header().Set("Content-Type", "application/json")
		page := fmt.Sprintf(`{"data":[%s,%s,%s],"has_more":true,"last_id":"next"}`, cleanupFixture("key_stale", "200"), cleanupFixture("key_null", "null"), cleanupFixture("key_zero", "0"))
		if r.URL.Query().Get("after") == "next" {
			page = fmt.Sprintf(`{"data":[%s,%s,%s],"has_more":false}`, cleanupFixture("key_recent", "1577836800"), cleanupFixture("key_before_creation", "99"), cleanupFixture("key_malformed", `"123"`))
		}
		_, _ = io.WriteString(w, page)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "keys", "cleanup", "--project-id", "proj_example", "--unused-before", "2020-01-01", "--format", "json")
	require.Equal(t, 0, got.code, got.stderr)
	assert.EqualValues(t, 2, requests.Load())
	assert.JSONEq(t, `{"project_id":"proj_example","unused_before":"2020-01-01","keys":[{"key_id":"key_stale","last_used_at":200,"status":"candidate"},{"key_id":"key_null","status":"unknown"},{"key_id":"key_zero","status":"unknown"},{"key_id":"key_before_creation","status":"unknown"},{"key_id":"key_malformed","status":"unknown"}],"recent_keys":1}`, got.stdout)
	assert.NotContains(t, got.stdout+got.stderr, "sensitive-fixture-marker")
}

func TestMainProjectKeyCleanupApply(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, deleteReceipt string
		status, gets, deletes              int
	}{
		{"confirmed", cleanupFixture("key_a", "200"), cleanupFixture("key_a", "200"), `{"id":"key_a","deleted":true,"object":"organization.project.api_key.deleted"}`, 0, 2, 1},
		{"changed", cleanupFixture("key_a", "200"), cleanupFixture("key_a", "201"), "", 1, 2, 0},
		{"unknown", cleanupFixture("key_a", "null"), "", "", 1, 1, 0},
		{"recent", cleanupFixture("key_a", "1577836800"), "", "", 1, 1, 0},
		{"other ID", cleanupFixture("key_b", "200"), "", "", 1, 1, 0},
		{"lost receipt", cleanupFixture("key_a", "200"), cleanupFixture("key_a", "200"), "", 1, 2, 1},
		{"wrong receipt", cleanupFixture("key_a", "200"), cleanupFixture("key_a", "200"), `{"id":"key_b","deleted":true,"object":"organization.project.api_key.deleted"}`, 1, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets, deletes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/organization/projects/proj_example/api_keys/key_a", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case "GET":
					if gets.Add(1) == 1 {
						_, _ = io.WriteString(w, tc.first)
					} else {
						_, _ = io.WriteString(w, tc.second)
					}
				case "DELETE":
					deletes.Add(1)
					if tc.deleteReceipt == "" {
						w.WriteHeader(503)
					} else {
						_, _ = io.WriteString(w, tc.deleteReceipt)
					}
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "keys", "cleanup", "--project-id", "proj_example", "--unused-before", "2020-01-01", "--key-id", "key_a", "--apply", "--yes", "--format", "json")
			assert.Equal(t, tc.status, got.code, got.stderr)
			assert.EqualValues(t, tc.gets, gets.Load())
			assert.EqualValues(t, tc.deletes, deletes.Load())
			if tc.status == 0 {
				assert.Contains(t, got.stdout, `"status":"deleted"`)
			}
			assert.NotContains(t, got.stdout+got.stderr, "sensitive-fixture-marker")
		})
	}
}

func TestMainProjectKeyCleanupRequiresScopeAndConfirmation(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	for _, args := range []string{"--apply --yes", "--apply --key-id key_a", "--key-id key_a --apply --dry-run --yes", "--yes", "--key-id ../bad --apply --yes", "--format csv"} {
		cmd := append([]string{"openai", "org", "keys", "cleanup", "--project-id", "proj_example", "--unused-before", "2020-01-01"}, strings.Fields(args)...)
		got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), cmd...)
		assert.NotZero(t, got.code, args)
	}
	assert.Zero(t, requests.Load())
}

func TestMainProjectKeyCleanupIncompleteInventory(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") != "" {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"message":"private-marker"}}`)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":[%s,%s,%s],"has_more":true,"last_id":"next"}`, cleanupFixture("key_duplicate", "200"), cleanupFixture("key_duplicate", "300"), cleanupFixture("key_single", "300"))
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "org", "keys", "cleanup", "--project-id", "proj_example", "--unused-before", "2020-01-01", "--dry-run", "--format", "json")
	require.Equal(t, 1, got.code, got.stderr)
	assert.Contains(t, got.stdout, `"key_id":"key_single"`)
	assert.Contains(t, got.stdout, `"http_status":403`)
	assert.NotContains(t, got.stdout, "key_duplicate")
	assert.NotContains(t, got.stdout+got.stderr, "private-marker")
}

func adminCleanupFixture(id, used string) string {
	return strings.Replace(cleanupFixture(id, used), "organization.project.api_key", "organization.admin_api_key", 1)
}

func TestMainAdminKeyCleanup(t *testing.T) {
	for _, tc := range []struct {
		name, first, second, receipt string
		wantCode, gets, deletes      int
	}{
		{"confirmed", adminCleanupFixture("admin_a", "200"), adminCleanupFixture("admin_a", "200"), `{"deleted":true,"id":"admin_a","object":"organization.admin_api_key.deleted"}`, 0, 2, 1},
		{"wrong key", adminCleanupFixture("admin_b", "200"), "", "", 1, 1, 0},
		{"wrong scope", cleanupFixture("admin_a", "200"), "", "", 1, 1, 0},
		{"null", adminCleanupFixture("admin_a", "null"), "", "", 1, 1, 0},
		{"changed since preview", adminCleanupFixture("admin_a", "200"), adminCleanupFixture("admin_a", "1577836800"), "", 1, 2, 0},
		{"wrong delete receipt", adminCleanupFixture("admin_a", "200"), adminCleanupFixture("admin_a", "200"), `{"deleted":true,"id":"admin_b","object":"organization.admin_api_key.deleted"}`, 1, 2, 1},
		{"lost response", adminCleanupFixture("admin_a", "200"), adminCleanupFixture("admin_a", "200"), "", 1, 2, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gets, deletes atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "org_demo", r.Header.Get("OpenAI-Organization"))
				assert.Equal(t, "/organization/admin_api_keys/admin_a", r.URL.Path)
				w.Header().Set("Content-Type", "application/json")
				switch r.Method {
				case "GET":
					if gets.Add(1) == 1 {
						_, _ = io.WriteString(w, tc.first)
					} else {
						_, _ = io.WriteString(w, tc.second)
					}
				case "DELETE":
					deletes.Add(1)
					if tc.receipt == "" {
						w.WriteHeader(503)
					} else {
						_, _ = io.WriteString(w, tc.receipt)
					}
				default:
					t.Errorf("unexpected method %s", r.Method)
				}
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "admin-api-keys", "cleanup", "--organization", "org_demo", "--unused-before", "2020-01-01", "--key-id", "admin_a", "--apply", "--yes", "--format", "json")
			require.Equal(t, tc.wantCode, got.code, got.stderr)
			assert.EqualValues(t, tc.gets, gets.Load())
			assert.EqualValues(t, tc.deletes, deletes.Load())
			if tc.wantCode == 0 {
				assert.Contains(t, got.stdout, `"organization_id":"org_demo"`)
				assert.Contains(t, got.stdout, `"status":"deleted"`)
				assert.NotContains(t, got.stdout, "project_id")
			}
			assert.NotContains(t, got.stdout+got.stderr, "sensitive-fixture-marker")
		})
	}
}

func TestMainAdminKeyCleanupPreviewAndScope(t *testing.T) {
	var reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "org_demo", r.Header.Get("OpenAI-Organization"))
		assert.Equal(t, "/organization/admin_api_keys", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") == "admin_old" {
			_, _ = fmt.Fprintf(w, `{"data":[%s],"has_more":false}`, adminCleanupFixture("admin_unknown", "null"))
			return
		}
		assert.Empty(t, r.URL.Query().Get("after"))
		_, _ = fmt.Fprintf(w, `{"data":[%s],"has_more":true}`, adminCleanupFixture("admin_old", "200"))
	}))
	defer server.Close()
	for _, path := range [][]string{{"admin", "admin-api-keys"}, {"admin", "organization", "admin-api-keys"}, {"admin:organization:admin-api-keys"}} {
		cmd := append([]string{"openai"}, path...)
		cmd = append(cmd, "cleanup", "--unused-before", "2020-01-01", "--format", "json")
		got := runMainDispatchWithEnv(t, "bash", append(keyInventoryEnv(server), "OPENAI_ORG_ID=org_demo"), cmd...)
		require.Equal(t, 0, got.code, got.stderr)
		assert.JSONEq(t, `{"organization_id":"org_demo","unused_before":"2020-01-01","keys":[{"key_id":"admin_old","last_used_at":200,"status":"candidate"},{"key_id":"admin_unknown","status":"unknown"}],"recent_keys":0}`, got.stdout)
	}
	require.EqualValues(t, 6, reads.Load())
	got := runMainDispatchWithEnv(t, "bash", append(keyInventoryEnv(server), "OPENAI_ORG_ID="), "openai", "admin", "admin-api-keys", "cleanup", "--unused-before", "2020-01-01", "--key-id", "admin_old", "--apply", "--yes")
	require.NotZero(t, got.code)
	assert.Contains(t, got.stderr, "Select the exact organization")
	assert.EqualValues(t, 6, reads.Load())
	conflict := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "admin", "admin-api-keys", "cleanup", "--organization", "org_demo", "--header", "OpenAI-Organization: org_other", "--unused-before", "2020-01-01", "--key-id", "admin_old", "--apply", "--yes")
	assert.NotZero(t, conflict.code)
	assert.Contains(t, conflict.stderr, "conflict")
	assert.EqualValues(t, 6, reads.Load())

}

func TestMainKeyCleanupRejectsRedirectEvidence(t *testing.T) {
	for _, scope := range []string{"admin", "project"} {
		for _, stage := range []string{"list", "first read", "last read", "delete"} {
			t.Run(scope+"/"+stage, func(t *testing.T) {
				var reads, writes atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, "org_demo", r.Header.Get("OpenAI-Organization"))
					w.Header().Set("Content-Type", "application/json")
					obj := "organization.project.api_key"
					if scope == "admin" {
						obj = "organization.admin_api_key"
					}
					metadata := strings.Replace(cleanupFixture("key_a", "200"), "organization.project.api_key", obj, 1)
					if r.Method == "DELETE" {
						writes.Add(1)
						w.WriteHeader(302)
						_, _ = fmt.Fprintf(w, `{"id":"key_a","deleted":true,"object":"%s.deleted"}`, obj)
						return
					}
					count := reads.Add(1)
					if stage == "list" || stage == "first read" || stage == "last read" && count == 2 {
						w.WriteHeader(302)
					}
					if stage == "list" {
						_, _ = fmt.Fprintf(w, `{"data":[%s],"has_more":false}`, metadata)
					} else {
						_, _ = io.WriteString(w, metadata)
					}
				}))
				defer server.Close()
				args := []string{"openai", "org", "keys", "cleanup", "--project-id", "proj_example"}
				if scope == "admin" {
					args = []string{"openai", "admin", "admin-api-keys", "cleanup"}
				}
				args = append(args, "--unused-before", "2020-01-01", "--organization", "org_demo", "--format", "json")
				if stage != "list" {
					args = append(args, "--key-id", "key_a", "--apply", "--yes")
				}
				got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
				require.NotZero(t, got.code)
				assert.NotContains(t, got.stdout, `"status":"deleted"`)
				assert.NotContains(t, got.stdout, `"status":"candidate"`)
				if stage == "delete" {
					assert.EqualValues(t, 1, writes.Load())
				} else {
					assert.Zero(t, writes.Load())
				}
			})
		}
	}
}

func TestMainKeyCleanupUsesEffectiveOrganization(t *testing.T) {
	for _, scope := range []string{"admin", "project"} {
		t.Run(scope, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "org_header", r.Header.Get("OpenAI-Organization"))
				w.Header().Set("Content-Type", "application/json")
				key := cleanupFixture("key_a", "200")
				if scope == "admin" {
					key = adminCleanupFixture("key_a", "200")
				}
				_, _ = io.WriteString(w, key)
			}))
			defer server.Close()
			args := []string{"openai", "org", "keys", "cleanup", "--project-id", "proj_a"}
			if scope == "admin" {
				args = []string{"openai", "admin", "admin-api-keys", "cleanup"}
			}
			args = append(args, "--unused-before", "2020-01-01", "--key-id", "key_a", "--format", "json")
			env := append(keyInventoryEnv(server), "OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_header")
			got := runMainDispatchWithEnv(t, "bash", env, args...)
			require.Zero(t, got.code, got.stderr)
			assert.Contains(t, got.stdout, `"organization_id":"org_header"`)
		})
	}
}
