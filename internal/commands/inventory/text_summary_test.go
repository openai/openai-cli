package inventory

import (
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/output/listview"
)

func TestTextSummary(t *testing.T) {
	r := report{
		Scope:   scope{ProjectID: "proj_demo", ProjectContext: "explicit_project_id"},
		Filters: []string{"project", "files", "users", "api_keys", "certificates", "model_permissions", "data_retention"},
		Families: []familyResult{
			{Name: "project", Selected: true, Complete: true, Items: []map[string]any{{"status": "active"}}},
			{Name: "files", Selected: true, Complete: true, Items: make([]map[string]any, 1240)},
			{Name: "vector_stores", Status: "not_selected"},
			{Name: "users", Selected: true, Complete: true, Items: []map[string]any{{"id": "hidden"}}},
			{Name: "api_keys", Selected: true, Status: "permission_denied", HTTPStatus: 403},
			{Name: "certificates", Selected: true, Complete: true},
			{Name: "model_permissions", Selected: true, Complete: true, Items: []map[string]any{{"mode": "deny_list", "model_ids": []string{"hidden"}}}},
			{Name: "data_retention", Selected: true, Complete: true, Items: []map[string]any{{"type": "organization_default"}}},
		},
	}
	const want = `proj_demo  ·  Active  ·  6 of 7 checks complete

API keys   Unknown (permission denied, HTTP 403)
           Check Admin API key permissions for this project.

Storage
  Files               1,240

Access
  Users                   1      Certificates           0

Settings
  Model permissions      1 model on the deny list
  Data retention         Organization default

For records and coverage, run
  openai inventory export --project-id proj_demo --only project,files,users,api-keys,certificates,model-permissions,data-retention
`
	if got := layoutFor(&strings.Builder{}).renderSummary(r, "openai", listview.Style{}); got != want {
		t.Fatalf("unexpected text summary:\n%s", got)
	}
}

func TestTerminalStorageSummary(t *testing.T) {
	r := report{
		Scope:   scope{ProjectID: "proj_demo", ProjectContext: "explicit_project_id"},
		Filters: []string{"files", "vector_stores"},
		Families: []familyResult{
			{Name: "files", Selected: true, Complete: true, Items: make([]map[string]any, 1240)},
			{Name: "vector_stores", Selected: true, Complete: true, Items: make([]map[string]any, 12)},
		},
	}
	const want = `Project  proj_demo

Storage
  1,240  Uploaded files
     12  Vector stores  (file search)

Export details as JSON
  openai inventory export --project-id proj_demo --only files,vector-stores
`
	layout := summaryLayout{width: 80, terminal: true}
	if got := layout.renderSummary(r, "openai", listview.Style{}); got != want {
		t.Fatalf("unexpected terminal summary:\n%s", got)
	}
	layout.width = 32
	got := layout.renderSummary(r, "openai", listview.NewHeadingStyle(colorprofile.TrueColor, "15;0"))
	if ansi.Strip(got) != strings.Replace(want, "  (file search)", "", 1) {
		t.Fatalf("lost a count or wrapped the explanation: %q", got)
	}
}

func TestInventorySummaryTheme(t *testing.T) {
	r := report{Scope: scope{ProjectID: "proj_demo", ProjectContext: "explicit_project_id"}, Filters: []string{"files", "users", "api_keys", "rate_limits"},
		Families: []familyResult{
			{Name: "files", Selected: true, Complete: true},
			{Name: "users", Selected: true, Complete: true},
			{Name: "api_keys", Selected: true, Status: "permission_denied", HTTPStatus: 403},
			{Name: "rate_limits", Selected: true, Complete: true},
		}}
	for _, layout := range []summaryLayout{{width: 80}, {width: 80, terminal: true}, {width: 42, terminal: true}} {
		plain := layout.renderSummary(r, "openai", listview.Style{})
		for _, hint := range []string{"0;15", "15;0", ""} {
			style := listview.NewHeadingStyle(colorprofile.TrueColor, hint)
			got := layout.renderSummary(r, "openai", style)
			if ansi.Strip(got) != plain || !strings.Contains(got, "  openai inventory export --project-id proj_demo --only files,users,api-keys,rate-limits\n") {
				t.Fatalf("style changed layout or export command: %q", got)
			}
			for _, label := range []string{"proj_demo", "Storage", "Access", "Settings"} {
				if !strings.Contains(got, style.Label(label)) {
					t.Errorf("missing shared heading style for %q", label)
				}
			}
			warning := "API keys   Unknown (permission denied, HTTP 403)"
			if layout.width < 62 {
				warning = "API keys   Unknown\n  permission denied, HTTP 403"
			}
			label := "For records and coverage, run"
			if layout.terminal {
				label = "Export details as JSON"
				if !strings.Contains(got, style.Warning("1 of 4 checks incomplete")) || !strings.Contains(plain, "0  Uploaded files") {
					t.Fatalf("lost a failed check or a valid zero: %q", got)
				}
			}
			if !strings.Contains(got, style.Warning(warning)) || !strings.Contains(got, style.Note(label)) {
				t.Error("missing warning or hint style")
			}
		}
	}
}

func TestTerminalCountsUnderPartialAccess(t *testing.T) {
	r := report{Scope: scope{ProjectID: "proj_demo"}, Families: []familyResult{
		{Name: "files", Selected: true, Status: "permission_denied", HTTPStatus: 403, Items: []map[string]any{{"id": "hidden"}}},
		{Name: "vector_stores", Selected: true, Complete: true, Items: make([]map[string]any, 2)},
		{Name: "vector_store_files", Selected: true, Complete: true, Items: make([]map[string]any, maxTotalItems-3)},
	}}
	for _, width := range []int{32, 80} {
		layout := summaryLayout{width: width, terminal: true}
		got := layout.renderSummary(r, "openai", listview.Style{})
		for _, want := range []string{"1 of 3 checks incomplete", "Files   1 found so far", "permission denied, HTTP 403", "     2  Vector stores", "99,997  File attachments"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %q", want, got)
			}
		}
		if strings.Contains(got, "Uploaded files") || strings.Contains(got, "hidden") || strings.Contains(got, "(across stores)") != (width == 80) {
			t.Fatalf("misleading terminal counts at width %d: %q", width, got)
		}
	}
}

func TestTextSummaryIncompletePages(t *testing.T) {
	r := report{Scope: scope{ProjectID: "proj_demo", ProjectContext: "explicit_project_id"}, Filters: []string{"files"}, Families: []familyResult{
		{Name: "files", Selected: true, Status: "permission_denied", HTTPStatus: 403, Items: []map[string]any{{"id": "file_private"}}},
	}}
	got := layoutFor(&strings.Builder{}).renderSummary(r, "'./my cli'", listview.Style{})
	for _, want := range []string{"0 of 1 check complete", "Files   1 found so far (permission denied, HTTP 403)", "Check API key permissions", "'./my cli' inventory export --project-id proj_demo --only files"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "file_private") || strings.Contains(got, "Admin") || strings.Contains(got, "Storage") {
		t.Fatalf("unexpected detail in partial report: %q", got)
	}
}

func TestTextSpendLimit(t *testing.T) {
	for _, tc := range []struct {
		cents        int64
		status, want string
	}{
		{50000, "enforcing", "$500 USD/month (enforced)"},
		{0, "inactive", "$0 USD/month (inactive)"},
		{5, "enforcing", "$0.05 USD/month (enforced)"},
		{120, "inactive", "$1.20 USD/month (inactive)"},
		{-1, "inactive", "-$0.01 USD/month (inactive)"},
		{math.MaxInt64, "enforcing", "$92233720368547758.07 USD/month (enforced)"},
		{math.MinInt64, "inactive", "-$92233720368547758.08 USD/month (inactive)"},
	} {
		f := familyResult{Name: "spend_limit", Items: []map[string]any{{"threshold_amount": tc.cents, "enforcement": map[string]any{"status": tc.status}}}}
		if got := settingValue(f); got != tc.want {
			t.Errorf("%d cents: got %q, want %q", tc.cents, got, tc.want)
		}
	}
}
