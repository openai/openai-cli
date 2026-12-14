package projectconfig

import (
	"strings"
	"testing"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/output/listview"
)

func TestPreviewLabelsTargetAndIsolatesApproval(t *testing.T) {
	p := plan{Status: "ready", Target: binding{Workspace: "demo", Organization: "org_demo", Project: "proj_demo", Endpoint: "https://example.invalid/"},
		Operations: []operation{{Key: "docs", Kind: "vector-store", Action: "create"}}, Approval: strings.Repeat("a", 64)}
	const target = "Plan ready  ·  demo\n  Organization  org_demo\n  Project       proj_demo\n  Endpoint      https://example.invalid/\n"
	style := listview.NewHeadingStyle(colorprofile.TrueColor, "0;15")
	view := preview(p, style)
	if plain := ansi.Strip(view); plain != preview(p, listview.Style{}) || !strings.HasPrefix(plain, target) ||
		!strings.HasSuffix(plain, "Approval SHA-256\n  "+p.Approval+"\n") {
		t.Fatalf("missing target or approval: %q", view)
	}
	p.Status, p.Approval, p.Target.Project = "blocked", "", ""
	p.Operations[0].Action = "blocked"
	if view := preview(p, style); !strings.Contains(view, style.Warning("Plan blocked")) || strings.Contains(view, "Approval") || strings.Contains(view, "Project") {
		t.Fatalf("unexpected blocked plan: %q", view)
	}
}

func TestMembershipPreviewIdentifiesEachProject(t *testing.T) {
	p := plan{Status: "ready", Operations: []operation{
		{Key: "left", Kind: "project-user", ID: "user_test", Action: "prune", Project: "proj_a", Depends: []string{"alpha", "beta"}},
		{Key: "right", Kind: "project-user", ID: "user_test", Action: "prune", Project: "proj_b", Depends: []string{"alpha", "beta"}},
		{Key: "other", Kind: "project-user", ID: "user_test", Action: "create", ProjectRef: "new"},
	}}
	view := preview(p, listview.Style{})
	for _, line := range []string{"left  (project-user)  user_test  project proj_a", "right  (project-user)  user_test  project proj_b", "other  (project-user)  user_test  project new"} {
		if !strings.Contains(view, line) {
			t.Errorf("missing target %q in %s", line, view)
		}
	}
}
