//go:build !windows

package main

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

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
