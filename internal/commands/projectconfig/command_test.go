package projectconfig

import (
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/output/listview"
)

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
