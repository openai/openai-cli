package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainOrganizationAuditEmptyProjects(t *testing.T) {
	const empty = `{"object":"list","data":[],"has_more":false}`
	const assigned = `{"data":[{"object":"organization.project.user","id":"user_a"}],"has_more":false}`
	const inactive = `{"data":[{"id":"key_lost","owner_project_access":"inactive"}],"has_more":false}`
	const unknown = `{"data":[{"object":"organization.project.api_key","id":"key_a","last_used_at":null}],"has_more":false}`
	for _, tc := range []struct {
		name, users, filtered, keys, cutoff, status string
		code                                        int
	}{
		{"empty", empty, empty, empty, "", "missing", 0},
		{"user alone", assigned, empty, empty, "", "present", 0},
		{"inactive owner suffices", empty, inactive, "", "", "present", 0},
		{"other owner", empty, empty, unknown, "", "present", 0},
		{"invalid key", empty, empty, assigned, "", "unknown", 1},
		{"numeric key ID", empty, empty, `{"data":[{"object":"organization.project.api_key","id":42}],"has_more":false}`, "", "unknown", 1},
		{"more keys", empty, empty, `{"data":[],"has_more":true}`, "", "unknown", 1},
		{"key list unavailable", empty, empty, "denied", "", "unknown", 1},
		{"users unavailable", "denied", empty, empty, "", "unknown", 1},
		{"inactive filter unavailable", empty, "denied", "", "", "unknown", 1},
		{"redirected list", empty, empty, "redirect", "", "unknown", 1},
		{"reuse empty inventory", empty, empty, empty, "2024-01-01", "missing", 0},
		{"reuse partial inventory", empty, empty, "denied", "2024-01-01", "unknown", 1},
		{"null usage is unknown", empty, empty, unknown, "0001-01-01", "present", 0},
		{"count recent keys", empty, empty, `{"data":[` + cleanupFixture("key_recent", "200") + `],"has_more":false}`, "1970-01-01", "present", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var probes, filtered atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				w.Header().Set("Content-Type", "application/json")
				body := empty
				switch strings.TrimPrefix(r.URL.Path, "/organization/projects/proj_a/") {
				case "users":
					body = tc.users
				case "service_accounts", "groups", "spend_alerts":
				case "/files", "/vector_stores":
					assert.Equal(t, "Bearer synthetic-inventory-api-key", r.Header.Get("Authorization"))
					assert.Equal(t, "proj_a", r.Header.Get("OpenAI-Project"))
					assert.Equal(t, "1", r.URL.Query().Get("limit"))
				case "api_keys":
					if r.URL.Query().Get("owner_project_access") == "inactive" {
						filtered.Add(1)
						body = tc.filtered
						break
					}
					probes.Add(1)
					body = tc.keys
					assert.Equal(t, "any", r.URL.Query().Get("owner_project_access"))
					limit := "1"
					if tc.cutoff != "" {
						limit = "100"
					}
					assert.Equal(t, limit, r.URL.Query().Get("limit"))
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
				}
				switch body {
				case "denied":
					w.WriteHeader(http.StatusForbidden)
					body = `{"error":{"message":"private-marker"}}`
				case "redirect":
					http.Redirect(w, r, "/other", http.StatusFound)
					return
				}
				_, _ = io.WriteString(w, body)
			}))
			defer srv.Close()
			args := []string{"openai", "org", "audit", "--empty-projects", "--project-id=proj_a", "--format=json"}
			if tc.cutoff != "" {
				args = append(args, "--unused-before="+tc.cutoff)
			}
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(srv), args...)
			require.Equal(t, tc.code, got.code, got.stdout+got.stderr)
			assert.Equal(t, int32(1), filtered.Load())
			if tc.keys == "" {
				assert.Zero(t, probes.Load())
			} else {
				assert.Equal(t, int32(1), probes.Load())
			}
			var report struct {
				Health  []struct{ Check, Status string }
				Unknown []struct{ Stage string }
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			assert.Contains(t, report.Health, struct{ Check, Status string }{"project_access_or_keys", tc.status})
			assert.Len(t, report.Unknown, tc.code)
			assert.NotContains(t, got.stdout+got.stderr, "private-marker")
			if tc.keys == unknown && tc.cutoff != "" {
				assert.Contains(t, got.stdout, `"key_id":"key_a","status":"unknown"`)
				assert.NotContains(t, got.stdout, "candidate")
			}
			if tc.name == "empty" {
				text := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(srv), "openai", "admin", "audit", "--project-id=proj_a", "--empty-projects")
				require.Zero(t, text.code, text.stderr)
				assert.Contains(t, text.stdout, "No visible access assignments or API keys.")
				assert.Contains(t, text.stdout, "No visible API keys, files or vector stores.")
				assert.Contains(t, text.stdout, "openai inventory --only files,vector-stores --project-id=proj_a")
				for _, setting := range []string{"OPENAI_PROJECT_ID=proj_other", "OPENAI_CUSTOM_HEADERS=Authorization: Bearer synthetic-override"} {
					env := append(keyInventoryEnv(srv), setting)
					manual := runMainDispatchWithEnv(t, "bash", env, "openai", "admin", "audit", "--project-id=proj_a", "--empty-projects")
					require.Equal(t, 1, manual.code, manual.stderr)
					assert.Contains(t, manual.stdout, "Files: unknown · Vector stores: unknown")
					assert.NotContains(t, manual.stdout, "inventory --only")
					assert.Contains(t, manual.stdout, "admin projects retrieve --project-id=proj_a")
					assert.NotContains(t, manual.stdout+manual.stderr, "synthetic-override")
				}
			}
		})
	}
}

func TestMainOrganizationAuditRejectsRouteOverrides(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("audit sent an overridden request")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	for _, header := range []string{"X-HTTP-Method-Override: HEAD", "X_Original_URL: /private-marker"} {
		args := []string{"openai", "org", "audit", "--empty-projects"}
		env := keyInventoryEnv(srv)
		for _, got := range []mainDispatchResult{
			runMainDispatchWithEnv(t, "bash", env, append(args, "--header", header)...),
			runMainDispatchWithEnv(t, "bash", append(env, "OPENAI_CUSTOM_HEADERS="+header), args...),
		} {
			require.NotZero(t, got.code)
			assert.Empty(t, got.stdout)
			assert.Contains(t, got.stderr, "method or route override")
			assert.NotContains(t, got.stderr, "private-marker")
		}
	}
}

func TestMainOrganizationAuditResourceEvidence(t *testing.T) {
	const empty = `{"object":"list","data":[],"has_more":false}`
	const owner = `{"data":[{"id":"user_owner","role":"owner","object":"organization.project.user"}],"has_more":false}`
	const file = `{"object":"list","data":[{"id":"file_private_marker","object":"file","filename":"private_marker"}],"has_more":true,"last_id":"file_private_marker"}`
	const store = `{"object":"list","data":[{"id":"vs_private_marker","object":"vector_store"}],"has_more":false}`
	for _, tc := range []struct {
		name, users, files, stores, apiKeys        string
		fileStatus, storeStatus, keyStatus, status string
		code                                       int
	}{
		{"owner without resources", owner, empty, empty, empty, "missing", "missing", "missing", "missing", 0},
		{"file without assignments", empty, file, empty, empty, "present", "missing", "missing", "present", 0},
		{"store without assignments", empty, empty, store, empty, "missing", "present", "missing", "present", 0},
		{"no project credential", owner, "", "", empty, "unknown", "unknown", "missing", "unknown", 1},
		{"files denied", empty, "denied", empty, empty, "unknown", "missing", "missing", "unknown", 1},
		{"invalid store page", empty, file, `{"data":[]}`, empty, "present", "unknown", "missing", "present", 1},
		{"keys for another project", owner, empty, empty, `{"data":[],"has_more":false,"project_id":"proj_other"}`, "missing", "missing", "unknown", "unknown", 1},
		{"orphan key cursor", owner, empty, empty, `{"data":[],"has_more":false,"last_id":"orphan"}`, "missing", "missing", "unknown", "unknown", 1},
		{"keys denied", owner, empty, empty, "denied", "missing", "missing", "unknown", "unknown", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var storageReads atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				w.Header().Set("Content-Type", "application/json")
				body := empty
				switch r.URL.Path {
				case "/files", "/vector_stores":
					assert.Equal(t, "Bearer synthetic-inventory-api-key", r.Header.Get("Authorization"))
					assert.Equal(t, "proj_demo", r.Header.Get("OpenAI-Project"))
					assert.Equal(t, "limit=1", r.URL.RawQuery)
					storageReads.Add(1)
					body = tc.files
					if r.URL.Path == "/vector_stores" {
						body = tc.stores
					}
				default:
					assert.Equal(t, "Bearer synthetic-inventory-admin-key", r.Header.Get("Authorization"))
					switch r.URL.Path {
					case "/organization/projects/proj_demo/users":
						body = tc.users
					case "/organization/projects/proj_demo/api_keys":
						if r.URL.Query().Get("owner_project_access") == "any" {
							body = tc.apiKeys
						}
					case "/organization/projects/proj_demo/groups", "/organization/projects/proj_demo/service_accounts", "/organization/projects/proj_demo/spend_alerts":
					default:
						t.Errorf("unexpected read: %s", r.URL.Path)
					}
				}
				if body == "denied" {
					w.WriteHeader(http.StatusForbidden)
					body = `{"error":{"message":"private_marker"}}`
				}
				_, _ = io.WriteString(w, body)
			}))
			defer srv.Close()
			env := keyInventoryEnv(srv)
			if tc.files == "" {
				env = append(env, "OPENAI_API_KEY=")
			}
			args := []string{"openai", "org", "audit", "--empty-projects", "--project-id=proj_demo"}
			got := runMainDispatchWithEnv(t, "bash", env, append(args, "--format=json")...)
			require.Equal(t, tc.code, got.code, got.stdout+got.stderr)
			var audit struct {
				Resources []map[string]string `json:"project_resources"`
				Unknown   []struct{ Stage, Reason string }
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &audit))
			assert.Equal(t, []map[string]string{{"project_id": "proj_demo", "api_keys": tc.keyStatus, "files": tc.fileStatus, "vector_stores": tc.storeStatus, "status": tc.status}}, audit.Resources)
			assert.Equal(t, tc.code != 0, len(audit.Unknown) > 0)
			assert.NotContains(t, got.stdout+got.stderr, "private_marker")
			text := runMainDispatchWithEnv(t, "bash", env, args...)
			require.Equal(t, tc.code, text.code, text.stderr)
			assert.NotContains(t, text.stdout+text.stderr, "private_marker")
			assert.Equal(t, tc.status == "missing", strings.Contains(text.stdout, "No visible API keys, files or vector stores."))
			if tc.files == "" {
				assert.Zero(t, storageReads.Load())
				assert.Contains(t, text.stdout, "OPENAI_API_KEY")
			} else {
				assert.Equal(t, int32(4), storageReads.Load())
			}
		})
	}
}

func TestMainOrganizationAuditNextCommands(t *testing.T) {
	const empty = `{"data":[],"has_more":false}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		w.Header().Set("Content-Type", "application/json")
		body := empty
		switch r.URL.Path {
		case "/organization/projects/proj_a/users", "/organization/projects/proj_a/groups", "/organization/projects/proj_a/service_accounts":
		case "/organization/projects/proj_a/api_keys":
			if r.URL.Query().Get("owner_project_access") == "any" {
				body = `{"data":[` + cleanupFixture("key_unknown", "null") + "," + cleanupFixture("key_old", "200") + `],"has_more":false}`
			}
		case "/organization/projects/proj_a/spend_alerts":
			w.WriteHeader(http.StatusMethodNotAllowed)
			body = `{"error":{"message":"private-marker"}}`
		case "/organization/spend_alerts":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	env := keyInventoryEnv(srv)
	args := []string{"openai", "admin", "audit", "--project-id=proj_a", "--unused-before=2024-01-01", "--organization-alerts"}
	got := runMainDispatchWithEnv(t, "bash", env, args...)
	require.Equal(t, 1, got.code)
	for _, want := range []string{"Coverage: partial", "Organization selection: implicit", "No resources changed.",
		"key_unknown · unknown", "key_old · candidate", "HTTP 405", "HTTP 404", "Project spend alerts: unknown", "Organization spend alerts: unknown",
		"openai auth status", "admin projects spend-alerts list --project-id=proj_a", "admin spend-alerts list",
		"admin projects api-keys list --owner-project-access=any --project-id=proj_a"} {
		assert.Contains(t, got.stdout, want)
	}
	assert.NotContains(t, got.stdout+got.stderr, "private-marker")
	assert.NotContains(t, got.stdout, "--apply")
	assert.NotContains(t, got.stdout, "sensitive-fixture-marker")
	explicit := runMainDispatchWithEnv(t, "bash", env, append(args, "--organization=org_secret")...)
	require.Equal(t, 1, explicit.code)
	assert.Contains(t, explicit.stdout, "Organization selection: explicit")
	assert.Contains(t, explicit.stdout, "Next subcommands")
	assert.NotContains(t, explicit.stdout, "organization selected by credential")
	assert.NotContains(t, explicit.stdout+explicit.stderr, "org_secret")
	report := runMainDispatchWithEnv(t, "bash", env, append(args, "--format=json")...)
	require.Equal(t, 1, report.code)
	assert.True(t, json.Valid([]byte(report.stdout)))
	assert.Contains(t, report.stdout, `"reason":"unsupported","http_status":405`)
	assert.Contains(t, report.stdout, `"reason":"not_found","http_status":404`)
}
