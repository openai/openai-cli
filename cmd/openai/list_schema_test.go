package main

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
	"go.yaml.in/yaml/v3"
)

// Match list commands to the GET responses they render. A method after "/" overrides list.
var listSchemaCases = []struct {
	resource, path string
	detail         bool
}{
	{"admin.organization.admin_api_keys", "/organization/admin_api_keys", false},
	{"admin.organization.certificates", "/organization/certificates", false},
	{"admin.organization.groups", "/organization/groups", false},
	{"admin.organization.groups.roles", "/organization/groups/{group_id}/roles", false},
	{"admin.organization.groups.users", "/organization/groups/{group_id}/users", false},
	{"admin.organization.health.alert_rules", "/organization/health/alert_rules", false},
	{"admin.organization.invites", "/organization/invites", false},
	{"admin.organization.projects", "/organization/projects", false},
	{"admin.organization.projects.api_keys", "/organization/projects/{project_id}/api_keys", false},
	{"admin.organization.projects.certificates", "/organization/projects/{project_id}/certificates", false},
	{"admin.organization.projects.groups", "/organization/projects/{project_id}/groups", false},
	{"admin.organization.projects.groups.roles", "/projects/{project_id}/groups/{group_id}/roles", false},
	{"admin.organization.projects.health.alert_rules", "/organization/projects/{project_id}/health/alert_rules", false},
	{"admin.organization.projects.rate_limits/list_rate_limits", "/organization/projects/{project_id}/rate_limits", false},
	{"admin.organization.projects.roles", "/projects/{project_id}/roles", false},
	{"admin.organization.projects.service_accounts", "/organization/projects/{project_id}/service_accounts", false},
	{"admin.organization.projects.spend_alerts", "/organization/projects/{project_id}/spend_alerts", false},
	{"admin.organization.projects.users", "/organization/projects/{project_id}/users", false},
	{"admin.organization.projects.users.roles", "/projects/{project_id}/users/{user_id}/roles", false},
	{"admin.organization.roles", "/organization/roles", false},
	{"admin.organization.spend_alerts", "/organization/spend_alerts", false},
	{"admin.organization.users", "/organization/users", false},
	{"admin.organization.users.roles", "/organization/users/{user_id}/roles", false},
	{"admin.organization.webhooks", "/organization/webhook_endpoints", false},
	{"admin.organization.webhooks.event_types", "/organization/webhook_event_types", false},
	{"audio.voice_consents", "/audio/voice_consents", false},
	{"beta.chatkit.threads", "/chatkit/threads", false},
	{"containers", "/containers", false},
	{"containers.files", "/containers/{container_id}/files", false},
	{"files", "/files", false},
	{"models", "/models", false},
	{"skills", "/skills", false},
	{"skills.versions", "/skills/{skill_id}/versions", false},
	{"vector_stores", "/vector_stores", false},
	{"vector_stores.file_batches/list_files", "/vector_stores/{vector_store_id}/file_batches/{batch_id}/files", false},
	{"vector_stores.files", "/vector_stores/{vector_store_id}/files", false},
	{"webhooks", "/webhook_endpoints", false},
	{"webhooks.event_types", "/webhook_event_types", false},
	// Failed requests, message content, audit events and provider settings need details.
	{"admin.organization.audit_logs", "/organization/audit_logs", true},
	{"admin.organization.external_keys", "/organization/external_keys", true},
	{"admin.organization.external_storage", "/organization/external_storage", true},
	{"batches", "/batches", true},
	{"beta.chatkit.threads/list_items", "/chatkit/threads/{thread_id}/items", true},
	{"beta.responses.input_items", "/responses/{response_id}/input_items?beta=true", true},
	{"chat.completions", "/chat/completions", true},
	{"chat.completions.messages", "/chat/completions/{completion_id}/messages", true},
	{"conversations.items", "/conversations/{conversation_id}/items", true},
	{"responses.input_items", "/responses/{response_id}/input_items", true},
}

// Exercise the actual list response examples. The terminal discovery tests
// separately check the installed command tree, aliases and custom viewers.
func TestListSchemaExamples(t *testing.T) {
	path := os.Getenv("OPENAI_CLI_TEST_OPENAPI")
	if path == "" {
		path = "../../api_reference/openapi.transformed.yml"
	}
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	type schema struct {
		Type       yaml.Node `yaml:"type"`
		Ref        string    `yaml:"$ref"`
		Required   []string  `yaml:"required"`
		Properties struct {
			Data struct {
				Items *schema `yaml:"items"`
			} `yaml:"data"`
		} `yaml:"properties"`
	}
	var spec struct {
		Paths map[string]struct {
			Get struct {
				Responses map[string]struct {
					Content map[string]struct {
						Schema schema `yaml:"schema"`
					} `yaml:"content"`
				} `yaml:"responses"`
				Meta struct {
					Examples yaml.Node `yaml:"examples"`
				} `yaml:"x-oaiMeta"`
			} `yaml:"get"`
		} `yaml:"paths"`
		Components struct {
			Schemas map[string]schema `yaml:"schemas"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(data, &spec))

	// Some endpoints provide an empty example page or no example. Check
	// every item, including these fixtures, against the response schema.
	fixtures := map[string]string{
		"ExternalKeyResource":             `{"object":"organization.external_key","id":"fixture_001","type":"aws","name":"Short","api_project_ids":[],"workspace_id":"sample","created_at":1700000000}`,
		"HealthAlertRuleResource":         `{"id":"fixture_001","object":"health.alert_rule","organization_id":"sample","name":"Short","enabled":true,"condition":{"type":"error_rate","threshold":0.4,"window_seconds":60,"status_class":"all","status_codes":null},"filters":{"project_ids":[],"models":[],"service_tiers":[],"observability_tags":[]},"notifications":{"webhook":{"enabled":true},"email":{"enabled":true,"org_owners":true,"project_owners":true,"addresses":[]}},"version":60,"created_at":1700000000,"updated_at":1700000000}`,
		"SkillResource":                   `{"id":"fixture_001","object":"skill","name":"Short","description":"sample","created_at":1700000000,"default_version":"1","latest_version":"1"}`,
		"SkillVersionResource":            `{"object":"skill.version","id":"fixture_001","skill_id":"sample","version":"1","created_at":1700000000,"name":"Short","description":"sample"}`,
		"VoiceConsentResource":            `{"object":"audio.voice_consent","id":"fixture_001","name":"Short","language":"en","created_at":1700000000}`,
		"OrganizationWebhookEndpointBody": `{"id":"fixture_001","object":"webhook_endpoint","created_at":1700000000,"updated_at":null,"name":"Short","url":"https://example.invalid/demo","event_types":["safety.warning_issued"],"signing_secret_hint":null}`,
		"WebhookEndpointBody":             `{"id":"fixture_001","object":"webhook_endpoint","created_at":1700000000,"name":"Short","url":"https://example.invalid/demo","event_types":["batch.completed"],"signing_secret_hint":null}`,
	}
	for _, tc := range listSchemaCases {
		t.Run(tc.resource, func(t *testing.T) {
			get := spec.Paths[tc.path].Get
			pageSchema := get.Responses["200"].Content["application/json"].Schema
			if pageSchema.Ref != "" {
				pageSchema = spec.Components.Schemas[strings.TrimPrefix(pageSchema.Ref, "#/components/schemas/")]
			}
			items := pageSchema.Properties.Data.Items
			require.NotNil(t, items, "expected data.items at %s", tc.path)
			// The page observer uses --max-items to distinguish SDK object
			// pagers from single-response catalogs with string items.
			resource, method, ok := strings.Cut(tc.resource, "/")
			if !ok {
				method = "list"
			}
			parent := commands.Command.Command(strings.NewReplacer(".", ":", "_", "-").Replace(resource))
			require.NotNil(t, parent)
			command := parent.Command(strings.ReplaceAll(method, "_", "-"))
			require.NotNil(t, command)
			hasCap := slices.ContainsFunc(command.Flags, func(flag cli.Flag) bool {
				return slices.Contains(flag.Names(), "max-items")
			})
			organizationCatalog := tc.resource == "admin.organization.webhooks.event_types"
			if organizationCatalog || tc.resource == "webhooks.event_types" {
				require.False(t, hasCap)
				// The catalog contains strings, including newly introduced event names.
				require.Equal(t, "string", items.Type.Value)
				input := gjson.Parse(`{"object":"list","data":["batch.completed","future.added"]}`)
				rows, _, full, err := transform.WebhookEventTypeRows(t.Context(), input, organizationCatalog)
				require.NoError(t, err)
				require.False(t, full)
				require.Len(t, rows, 2)
				require.Equal(t, "future.added", rows[1].Get("event").Str)
				return
			}
			name := strings.TrimPrefix(items.Ref, "#/components/schemas/")
			if name != "" {
				resolved, found := spec.Components.Schemas[name]
				require.True(t, found, "unknown schema %q", name)
				items = &resolved
			}
			examples := []*yaml.Node{&get.Meta.Examples}
			if get.Meta.Examples.Kind == yaml.SequenceNode {
				examples = get.Meta.Examples.Content
			}
			var item gjson.Result
			for _, node := range examples {
				var example struct{ Response string }
				require.NoError(t, node.Decode(&example))
				item = gjson.Get(example.Response, "data.0")
				if item.Exists() {
					break
				}
			}
			if !item.Exists() {
				item = gjson.Parse(fixtures[name])
			}
			require.True(t, item.IsObject(), "expected a list item from %s", tc.path)
			require.True(t, hasCap)
			require.NoError(t, checkListSchemaFields(name, items.Required, item))
			operation := "(resource) " + resource + " > (method) " + method
			// One row with additional metadata must not change the rest of the page.
			expanded := gjson.Parse(strings.TrimSuffix(item.Raw, "}") + `,"extra_flag":false,"revision":0,"region_hint":"test","future":null}`)
			if tc.resource == "models" {
				rows, ok, err := transform.ProjectModelsList(t.Context(), []gjson.Result{item, expanded}, false)
				require.NoError(t, err)
				require.True(t, ok)
				require.Len(t, rows, 2)
				require.Equal(t, rows[0], rows[1])
				return
			}
			base, err := transform.ProjectListTable(t.Context(), operation, []gjson.Result{item})
			require.NoError(t, err)
			page, err := transform.ProjectListTable(t.Context(), operation, []gjson.Result{item, expanded})
			require.NoError(t, err)
			if tc.detail {
				require.Empty(t, base.Headers)
				require.Empty(t, page.Headers)
				return
			}
			require.NotEmpty(t, base.Headers)
			require.Equal(t, base.Headers, page.Headers)
			require.Equal(t, [][]string{base.Rows[0], base.Rows[0]}, page.Rows)
			if tc.resource == "admin.organization.projects.api_keys" && item.Get("status").Exists() {
				require.Contains(t, page.Headers, "KEY STATUS")
			}
		})
	}
}

func checkListSchemaFields(name string, required []string, item gjson.Result) error {
	for _, field := range required {
		if !item.Get(field).Exists() {
			return fmt.Errorf("%q requires %q", name, field)
		}
	}
	return nil
}

func TestListSchemaFieldDiagnostics(t *testing.T) {
	item := gjson.Parse(`{"id":"test","name":null}`)
	require.NoError(t, checkListSchemaFields("Model", []string{"id", "name"}, item))
	err := checkListSchemaFields("Model\u202e", []string{"id", "missing\x1b[2J\n日"}, item)
	require.EqualError(t, err, `"Model\u202e" requires "missing\x1b[2J\n日"`)
}
