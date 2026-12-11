//go:build !windows

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainAdminAPIKeyListTable(t *testing.T) {
	resource := keyInventoryResources[0]
	const firstID = "key_fixture_full_copyable_001"
	const secondID = "key_fixture_full_copyable_002"
	record := `{"object":"organization.admin_api_key","id":%q,"name":%q,"redacted_value":%q,"created_at":1781135168,"expires_at":null,"owner":{"object":"organization.user","type":"user","id":"user_fixture","name":"Synthetic owner","role":"owner","created_at":1781135168}}`
	mask := "synthetic-start-" + strings.Repeat("*", 112) + "-synthetic-end"
	body := keyInventoryPage(fmt.Sprintf(record, firstID, "First key", mask)+","+fmt.Sprintf(record, secondID, "Second key", mask), secondID, false)
	for _, tc := range []struct {
		name, action string
		route        []string
		flags        []string
		width        int
		compact      bool
	}{
		{"default shortcut", "discover", resource.routes[2], nil, 120, true},
		{"canonical pager", "discover", resource.routes[1], []string{"--pager"}, 120, true},
		{"print colon route", "print-return", resource.routes[0], []string{"--browse=false"}, 67, true},
		{"narrow fallback", "print-return", resource.routes[2], []string{"--browse=false"}, 38, false},
		{"explicit text", "print-return", resource.routes[2], []string{"--format", "text"}, 120, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, body)
			args := append([]string{"openai"}, resource.command(tc.route, "list")...)
			screen := runResourceListObserver(t, map[string]any{
				"endpoint": server.URL, "home": t.TempDir(), "args": append(args, tc.flags...),
				"mode": "populated", "action": tc.action, "expected": 0, "width": tc.width, "height": 48,
			})
			require.Contains(t, screen, firstID)
			require.Contains(t, screen, secondID)
			require.Contains(t, screen, "First key")
			require.Contains(t, screen, "Second key")
			require.Contains(t, screen, "[redacted]")
			require.NotContains(t, screen, "synthetic-start")
			require.NotContains(t, screen, "synthetic-end")
			require.NotContains(t, screen, "******")
			if tc.compact {
				// The PTY observer strips cursor moves that position pager columns.
				require.Regexp(t, `NAME *OWNER *MASKED KEY *ADMIN KEY ID`, screen)
				require.NotContains(t, screen, "Redacted value:")
			} else {
				require.Contains(t, screen, "Redacted value: [redacted]")
				require.NotContains(t, screen, "MASKED KEY")
			}
			request := globalFlagsOneRequest(t, requests)
			require.Equal(t, http.MethodGet, request.method)
			require.Equal(t, "/v1"+resource.path, request.path)
		})
	}
}

func TestMainKeyInventoryTerminalScope(t *testing.T) {
	for _, resource := range keyInventoryResources {
		for _, option := range []string{"default", "--pager", "--browse=false"} {
			for _, empty := range []bool{false, true} {
				state := "populated"
				if empty {
					state = "empty"
				}
				t.Run(resource.name+"/"+option+"/"+state, func(t *testing.T) {
					// All-scalar records would otherwise get a dynamic table.
					record := fmt.Sprintf(`{"object":%q,"id":"inventory_001","name":"Synthetic inventory","status":"active","expires_at":1800000000,"value":"synthetic-inventory-secret"}`, resource.object)
					body := keyInventoryPage(record, "inventory_001", false)
					markers := []string{resource.heading, "inventory_001", "Synthetic inventory", "Status: active", "Expires at:"}
					if empty {
						body = `{"object":"list","data":[],"has_more":false}`
						markers = []string{keyInventoryEmptyOutput(resource)}
					}
					server, requests := globalFlagsServer(t, body)
					args := append([]string{"openai"}, resource.command(resource.routes[len(resource.routes)-1], "list")...)
					action := "discover"
					if option != "default" {
						args = append(args, option)
					}
					if option == "--browse=false" {
						action = "print-return"
					}
					screen := runResourceListObserver(t, map[string]any{
						"endpoint": server.URL, "home": t.TempDir(), "args": args, "mode": state,
						"action": action, "expected": 0, "width": 120,
					})
					for _, marker := range markers {
						require.Contains(t, screen, marker)
					}
					if !empty {
						if resource.object == "organization.project.service_account" {
							require.Contains(t, screen, "Expires at: 1800000000")
						} else {
							require.Regexp(t, `Expires at: [0-9]{2}/[0-9]{2}/[0-9]{4} [0-9]{2}:[0-9]{2}:[0-9]{2} (AM|PM) [+-][0-9]{2}:[0-9]{2}`, screen)
						}
					}
					require.NotContains(t, screen, "No results.")
					require.NotContains(t, screen, "synthetic-inventory-secret")
					request := globalFlagsOneRequest(t, requests)
					require.Equal(t, http.MethodGet, request.method)
					require.Equal(t, "/v1"+resource.path, request.path)
				})
			}
		}
	}
}

func TestMainProjectInventoryTables(t *testing.T) {
	for _, resource := range keyInventoryResources[1:] {
		keys := resource.object == "organization.project.api_key"
		id1, id2 := "acct_fixture_001", "acct_fixture_002"
		record := `{"object":"organization.project.service_account","id":%q,"name":%q,"role":"member","created_at":1700000000}`
		first, second := fmt.Sprintf(record, id1, "Build account"), fmt.Sprintf(record, id2, "Deploy account")
		header := `NAME *ROLE *ACCOUNT ID · proj_inventory`
		if keys {
			id1, id2 = "key_fixture_001", "key_fixture_002"
			first, second = projectKeyFixture(id1, "Build key", "user", "Avery"), projectKeyFixture(id2, "Deploy key", "service_account", "CI bot")
			// Current responses include credential status independently of owner access.
			first = strings.TrimSuffix(first, "}") + `,"status":"active","deleted_at":null,"spend_limit":null}`
			second = strings.TrimSuffix(second, "}") + `,"status":"inactive","deleted_at":null,"expires_at":1710000000}`
			header = `NAME *OWNER *MASKED KEY *KEY STATUS *KEY ID · proj_inventory`
		}
		for _, route := range resource.routes {
			t.Run(strings.Join(route, " "), func(t *testing.T) {
				cursors := make(chan string, 4)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					assert.Equal(t, http.MethodGet, r.Method)
					assert.Equal(t, "/v1"+resource.path, r.URL.Path)
					cursor := r.URL.Query().Get("after")
					cursors <- cursor
					w.Header().Set("Content-Type", "application/json")
					switch cursor {
					case "":
						fmt.Fprint(w, keyInventoryPage(first, id1, true))
					case id1:
						fmt.Fprint(w, keyInventoryPage(second, id2, false))
					default:
						w.WriteHeader(http.StatusBadRequest)
					}
				}))
				t.Cleanup(server.Close)
				args := append([]string{"openai"}, route...)
				args = append(args, "list", "proj_inventory", "--browse=false", "--max-items", "-1")
				screen := runResourceListObserver(t, map[string]any{
					"endpoint": server.URL, "home": t.TempDir(), "args": args, "mode": "populated",
					"action": "print-return", "expected": 0, "width": 80, "height": 40,
				})
				require.Regexp(t, header, screen)
				require.NotContains(t, screen, "ID:")
				for _, id := range []string{id1, id2} {
					require.Equal(t, 1, strings.Count(screen, id))
				}
				if keys {
					require.Regexp(t, `Build key +Avery +\[redacted\] +active +key_fixture_001`, screen)
					require.Regexp(t, `Deploy key +CI bot +\[redacted\] +inactive +key_fixture_002`, screen)
					require.NotContains(t, screen, "fixture-preview")
				}
				require.Len(t, cursors, 2)
				require.Empty(t, <-cursors)
				require.Equal(t, id1, <-cursors)
			})
		}
	}
}

func projectKeyFixture(id, name, kind, owner string) string {
	return fmt.Sprintf(`{"object":"organization.project.api_key","id":%q,"name":%q,"redacted_value":"fixture-preview-***","owner_project_access":"active","last_used_at":null,"created_at":1700000000,"owner":{"type":%q,%q:{"id":"owner_fixture","name":%q,"role":"member","created_at":1700000000}}}`, id, name, kind, kind, owner)
}

func TestMainProjectKeyTableFallback(t *testing.T) {
	key := projectKeyFixture("key_fixture_001", "Build key", "user", "Avery")
	for _, tc := range []struct {
		name, action, body string
		flags              []string
		width              int
		table, preview     bool
	}{
		{"automatic", "discover", key, nil, 80, true, false},
		{"status alone", "discover", strings.TrimSuffix(key, "}") + `,"status":"active"}`, nil, 80, true, false},
		{"current full-screen", "discover", strings.TrimSuffix(key, "}") + `,"status":"active","deleted_at":null,"expires_at":null}`, []string{"--pager"}, 80, true, false},
		{"full-screen", "discover", key, []string{"--pager"}, 80, true, false},
		{"narrow", "print-return", key, []string{"--browse=false"}, 26, false, false},
		{"unfamiliar fields", "print-return", strings.TrimSuffix(key, "}") + `,"detail":"retain me","value":"synthetic-only-secret"}`, []string{"--browse=false"}, 100, false, false},
		{"explicit details", "print-return", key, []string{"--format", "text"}, 100, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, keyInventoryPage(tc.body, "key_fixture_001", false))
			args := append([]string{"openai", "projects", "api-keys", "list", "proj_inventory"}, tc.flags...)
			screen := runResourceListObserver(t, map[string]any{"endpoint": server.URL, "home": t.TempDir(), "args": args, "mode": "populated", "action": tc.action, "expected": 0, "width": tc.width, "height": 46})
			require.Contains(t, screen, "proj_inventory")
			require.Contains(t, screen, "key_fixture_001")
			require.Equal(t, tc.table, strings.Contains(screen, "MASKED KEY"))
			require.Equal(t, tc.preview, strings.Contains(screen, "fixture-preview"))
			require.NotContains(t, screen, "synthetic-only-secret")
			if tc.name == "unfamiliar fields" {
				require.Contains(t, screen, "retain me")
			}
			if !tc.table {
				require.Contains(t, screen, "Name:")
			}
			globalFlagsOneRequest(t, requests)
		})
	}
}
