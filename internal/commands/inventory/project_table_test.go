package inventory

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/output/listview"
)

func TestProjectTableFitsFullValues(t *testing.T) {
	projects := []inventoryProject{{id: "proj_a"}, {id: "proj_longest"}}
	selected := []string{"project", "files", "service_accounts"}
	const header = "Project ID     Status       Files   Service accounts"
	width := len(header)
	for _, names := range [][]string{{"spend_limit"}, {"files", "model_permissions"}, {"vector_store_files"}} {
		if newProjectTable(projects, names, 120) != nil {
			t.Fatalf("lost policy values or per-store coverage for %v", names)
		}
	}
	if newProjectTable(projects, selected, width-1) != nil || newProjectTable(nil, selected, width) != nil {
		t.Fatal("expected labeled output for a narrow or empty selection")
	}
	table := newProjectTable(projects, selected, width)
	if table == nil || table.header != header+"\n" {
		t.Fatalf("wrong layout: %+v", table)
	}
	r := report{Scope: scope{ProjectID: "proj_longest"}, Families: []familyResult{
		{Name: "project", Selected: true, Complete: true, Items: []map[string]any{{"status": "archived"}}},
		{Name: "files", Selected: true, Complete: true, Items: make([]map[string]any, maxTotalItems)},
		{Name: "service_accounts", Selected: true, Complete: true},
	}}
	if got := table.row(r, listview.Style{}); got != "proj_longest   Archived   100,000                  0\n" {
		t.Errorf("wrong counts: %q", got)
	}
}

func TestProjectTablePreservesPartialCounts(t *testing.T) {
	table := newProjectTable([]inventoryProject{{id: "proj_a"}}, []string{"users"}, 40)
	r := report{Scope: scope{ProjectID: "proj_a"}, Families: []familyResult{
		{Name: "users", Selected: true, Status: "permission_denied", HTTPStatus: 403, Items: []map[string]any{{"id": "hidden"}}},
	}}
	style := listview.NewHeadingStyle(colorprofile.TrueColor, "15;0")
	row := table.row(r, style)
	if !strings.Contains(row, style.Warning("  Users   permission denied, HTTP 403 (1 found so far)")) ||
		ansi.Strip(row) != "proj_a       Partial\n  Users   permission denied, HTTP 403 (1 found so far)\n  Check Admin API key permissions.\n" {
		t.Fatalf("lost partial count or permission guidance: %q", row)
	}
	if !strings.Contains(table.totals(discovery{Status: "explicit", Count: 1}, style, 40), style.Warning("Incomplete projects  1 of 1")) {
		t.Fatal("lost failure in totals")
	}
}
