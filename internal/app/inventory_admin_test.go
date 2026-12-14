package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

// Keep the expected routes and exported fields independent of the inventory registry.
type inventoryAdminPage struct {
	query string
	code  int
	body  string
}

const (
	inventoryProjectPath  = "/v1/organization/projects/proj_synthetic/"
	opaqueInventoryCursor = "https://example.invalid/?q=a&v=b"
	hostedToolsBody       = `{"file_search":{"enabled":true,"private":"synthetic-content-secret"},"web_search":{"enabled":false},
		"image_generation":{"enabled":true},"mcp":{"enabled":false},"code_interpreter":{"enabled":true},
		"future_tool":{"enabled":true,"secret":"synthetic-content-secret"}}`
)

func TestInventoryAdminResources(t *testing.T) {
	for _, tc := range []struct {
		name, path string
		pages      []inventoryAdminPage
		items      string
	}{
		{
			"hosted_tools", inventoryProjectPath + "hosted_tool_permissions",
			[]inventoryAdminPage{{"", 200, hostedToolsBody}},
			`[{"file_search":{"enabled":true},"web_search":{"enabled":false},"image_generation":{"enabled":true},
				"mcp":{"enabled":false},"code_interpreter":{"enabled":true}}]`,
		},
		{
			"model_permissions", inventoryProjectPath + "model_permissions",
			[]inventoryAdminPage{{"", 200, `{"object":"project.model_permissions","mode":"allow_list","model_ids":["gpt-4o"],"future":"synthetic-content-secret"}`}},
			`[{"object":"project.model_permissions","mode":"allow_list","model_ids":["gpt-4o"]}]`,
		},
		{
			"data_retention", inventoryProjectPath + "data_retention",
			[]inventoryAdminPage{{"", 200, `{"object":"project.data_retention","type":"zero_data_retention","future":"synthetic-content-secret"}`}},
			`[{"object":"project.data_retention","type":"zero_data_retention"}]`,
		},
		{
			"spend_limit", inventoryProjectPath + "spend_limit",
			[]inventoryAdminPage{{"", 200, `{"object":"project.spend_limit","threshold_amount":12345,"currency":"USD","interval":"month",
				"enforcement":{"status":"enforcing","future":"synthetic-content-secret"},"future":"synthetic-content-secret"}`}},
			`[{"object":"project.spend_limit","threshold_amount":12345,"currency":"USD","interval":"month","enforcement":{"status":"enforcing"}}]`,
		},
		{
			"certificates", inventoryProjectPath + "certificates",
			[]inventoryAdminPage{
				{"limit=100", 200, `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_a","active":true,
					"created_at":1700000000,"name":"synthetic-content-secret","certificate_details":{"valid_at":42,"expires_at":100,"private":"synthetic-content-secret"}}],
					"has_more":true,"first_id":"cert_a","last_id":"cert_a"}`},
				{"after=cert_a&limit=100", 200, `{"object":"list","data":[{"object":"organization.project.certificate","id":"cert_b","active":false,
					"created_at":1700000001,"name":null,"certificate_details":{"valid_at":42,"expires_at":100}}],"has_more":false,"first_id":"cert_b","last_id":"cert_b"}`},
			},
			`[{"object":"organization.project.certificate","id":"cert_a","active":true,"created_at":1700000000},
			  {"object":"organization.project.certificate","id":"cert_b","active":false,"created_at":1700000001}]`,
		},
		{
			"roles", "/v1/projects/proj_synthetic/roles",
			[]inventoryAdminPage{
				{"limit=100", 200, `{"object":"list","data":[{"object":"role","id":"role_a","predefined_role":true,"name":"synthetic-content-secret",
					"permissions":["synthetic-content-secret"]}],"has_more":true,"next":"https://example.invalid/?q=a&v=b"}`},
				{"after=" + url.QueryEscape(opaqueInventoryCursor) + "&limit=100", 200,
					`{"object":"list","data":[{"object":"role","id":"role_b","predefined_role":false}],"has_more":false,"next":null}`},
			},
			`[{"object":"role","id":"role_a","predefined_role":true},{"object":"role","id":"role_b","predefined_role":false}]`,
		},
		{
			"health_alert_rules", inventoryProjectPath + "health/alert_rules",
			[]inventoryAdminPage{
				{"limit=100", 200, `{"object":"page","data":[],"has_more":true,"next":"https://example.invalid/?q=a&v=b"}`},
				{"limit=100&page=" + url.QueryEscape(opaqueInventoryCursor), 200, `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a",
					"organization_id":"org_synthetic","enabled":true,"version":1,"created_at":123,"updated_at":456,"name":"synthetic-content-secret",
					"condition":{"secret":"synthetic-content-secret"},"notifications":["synthetic-content-secret"]}],"has_more":false,"next":null}`},
			},
			`[{"object":"health.alert_rule","id":"rule_a","enabled":true,"version":1,"created_at":123,"updated_at":456}]`,
		},
		{
			"spend_alerts", inventoryProjectPath + "spend_alerts",
			[]inventoryAdminPage{
				{"limit=100", 200, `{"object":"list","data":[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month",
					"notification_channel":{"recipients":["synthetic-content-secret"],"subject_prefix":"synthetic-content-secret"}}],"has_more":true,"first_id":"alert_a","last_id":"alert_a"}`},
				{"after=alert_a&limit=100", 200, `{"object":"list","data":[{"id":"alert_b","object":"project.spend_alert","threshold_amount":200,
					"currency":"USD","interval":"month"}],"has_more":false,"first_id":"alert_b","last_id":"alert_b"}`},
			},
			`[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month"},
			  {"id":"alert_b","object":"project.spend_alert","threshold_amount":200,"currency":"USD","interval":"month"}]`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("complete", func(t *testing.T) {
				checkInventoryAdminExport(t, tc.name, tc.path, tc.pages, "complete", tc.items)
			})
			for _, failure := range []struct {
				name   string
				code   int
				status string
			}{
				{"api_key_only", 401, "permission_denied"},
				{"forbidden", 403, "permission_denied"},
				{"not_found", 404, "request_failed"},
			} {
				t.Run(failure.name, func(t *testing.T) {
					page := inventoryAdminPage{tc.pages[0].query, failure.code, `{"error":"synthetic-denial-secret"}`}
					checkInventoryAdminExport(t, tc.name, tc.path, []inventoryAdminPage{page}, failure.status, "[]")
				})
			}
		})
	}
}

func TestInventoryAdminSecondPageDenied(t *testing.T) {
	t.Run("health_alert_rules", func(t *testing.T) {
		checkInventoryAdminExport(t, "health_alert_rules", inventoryProjectPath+"health/alert_rules", []inventoryAdminPage{
			{"limit=100", 200, `{"object":"page","data":[{"object":"health.alert_rule","id":"rule_a","enabled":true}],"has_more":true,"next":"cursor_2"}`},
			{"limit=100&page=cursor_2", 403, "synthetic-denial-secret"},
		}, "permission_denied", `[{"object":"health.alert_rule","id":"rule_a","enabled":true}]`)
	})
	t.Run("spend_alerts", func(t *testing.T) {
		checkInventoryAdminExport(t, "spend_alerts", inventoryProjectPath+"spend_alerts", []inventoryAdminPage{
			{"limit=100", 200, `{"object":"list","data":[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month",
				"notification_channel":{"recipients":["synthetic-content-secret"]}}],"has_more":true,"first_id":"alert_a","last_id":"alert_a"}`},
			{"after=alert_a&limit=100", 403, "synthetic-denial-secret"},
		}, "permission_denied", `[{"id":"alert_a","object":"project.spend_alert","threshold_amount":100,"currency":"USD","interval":"month"}]`)
	})
}

func TestInventoryModelPermissionsIDLimit(t *testing.T) {
	body := `{"object":"project.model_permissions","mode":"allow_list","model_ids":[` + strings.Repeat(`"m",`, 100000) + `"synthetic-content-secret"]}`
	checkInventoryAdminExport(t, "model_permissions", inventoryProjectPath+"model_permissions", []inventoryAdminPage{{"", 200, body}}, "limit_reached", "[]")
}

func checkInventoryAdminExport(t *testing.T, name, path string, pages []inventoryAdminPage, status, items string) {
	t.Helper()
	var out, diagnostic bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &diagnostic
	// The 401 case exercises a project key without an Admin API key.
	apiOnly := pages[0].code == http.StatusUnauthorized
	if apiOnly {
		t.Setenv("OPENAI_ADMIN_KEY", "")
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := int(calls.Add(1)) - 1
		if i >= len(pages) {
			t.Error("unexpected extra request")
			http.Error(w, "unexpected", 500)
			return
		}
		page := pages[i]
		if r.Method != "GET" || r.URL.Path != path || r.URL.RawQuery != page.query || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.ContentLength != 0 {
			t.Errorf("unexpected request for page %d", i+1)
		}
		if apiOnly {
			if r.Header.Get("Authorization") != "" {
				t.Error("credential sent without an Admin API key")
			}
		} else if r.Header.Get("Authorization") != "Bearer synthetic-admin-credential" {
			t.Error("wrong credential class")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(page.code)
		_, _ = io.WriteString(w, page.body)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--only", strings.ReplaceAll(name, "_", "-")})
	require.Equal(t, len(pages), int(calls.Load()))
	complete := status == "complete"
	require.Equal(t, complete, err == nil)
	for _, secret := range []string{"synthetic-content-secret", "synthetic-denial-secret", "synthetic-admin-credential", "synthetic-api-credential", opaqueInventoryCursor, "cursor_2"} {
		require.NotContains(t, out.String(), secret)
		require.NotContains(t, diagnostic.String(), secret)
		if err != nil {
			require.NotContains(t, err.Error(), secret)
		}
	}
	var report struct {
		Complete bool
		Families []struct {
			Name, Status       string
			Selected, Complete bool
			Pages              int
			HTTPStatus         int `json:"http_status"`
			Items              json.RawMessage
		}
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Equal(t, complete, report.Complete)
	accepted := len(pages)
	if !complete {
		accepted--
	}
	selected := 0
	for _, family := range report.Families {
		if family.Name != name {
			require.False(t, family.Selected)
			continue
		}
		selected++
		require.True(t, family.Selected)
		require.Equal(t, complete, family.Complete)
		require.Equal(t, status, family.Status)
		require.Equal(t, accepted, family.Pages)
		if code := pages[len(pages)-1].code; code != 200 {
			require.Equal(t, code, family.HTTPStatus)
		}
		require.JSONEq(t, items, string(family.Items))
	}
	require.Equal(t, 1, selected)
}

func TestInventoryHostedToolsTextSummary(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, hostedToolsBody)
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "--format", "text", "inventory", "--project-id", "proj_synthetic", "--only", "hosted-tools"})
	if err != nil || calls.Load() != 1 {
		t.Fatalf("text summary failed: calls=%d err=%v", calls.Load(), err)
	}
	for _, want := range []string{"proj_synthetic  ·  1 of 1 check complete", "Hosted tools           3 of 5 enabled", "openai inventory export --project-id proj_synthetic --only hosted-tools"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("text summary missing %q", want)
		}
	}
	if strings.Contains(out.String(), "synthetic-content-secret") || strings.Contains(out.String(), "synthetic-admin-credential") {
		t.Fatal("sensitive fixture reached text summary")
	}
}
