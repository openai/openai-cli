package inventory

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

func TestModelPermissionIDLimit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		count    int
		complete bool
		status   string
	}{
		{"at_limit", maxTotalItems, true, "complete"},
		{"over_limit", maxTotalItems + 1, false, "limit_reached"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"object":"project.model_permissions","mode":"allow_list","model_ids":[` + strings.Repeat(`"m",`, tc.count-1) + `"m"]}`
			r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"model_permissions"}, nil, func(context.Context, family, string, url.Values) ([]byte, int, error) {
				return []byte(body), 200, nil
			})
			var selected *familyResult
			for i := range r.Families {
				if r.Families[i].Name == "model_permissions" {
					selected = &r.Families[i]
				}
			}
			if selected == nil || !selected.Selected || selected.Complete != tc.complete || selected.Status != tc.status || r.Complete != tc.complete {
				t.Fatalf("unexpected limit result: report complete=%v", r.Complete)
			}
			if tc.complete {
				if selected.Pages != 1 || len(selected.Items) != 1 {
					t.Fatalf("expected one validated policy, got %d pages and %d items", selected.Pages, len(selected.Items))
				}
				ids, ok := selected.Items[0]["model_ids"].([]string)
				if !ok || len(ids) != tc.count {
					t.Fatalf("expected %d model IDs, got %d", tc.count, len(ids))
				}
			} else if selected.Pages != 0 || len(selected.Items) != 0 {
				t.Fatalf("over-limit policy retained: pages=%d items=%d", selected.Pages, len(selected.Items))
			}
		})
	}
}

func TestModelPermissionLimitRetainsOtherFamily(t *testing.T) {
	body := `{"object":"project.model_permissions","mode":"allow_list","model_ids":[` + strings.Repeat(`"m",`, maxTotalItems) + `"m"]}`
	calls := 0
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"files", "model_permissions"}, nil, func(_ context.Context, f family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		if f.name == "files" {
			return []byte(`{"object":"list","data":[{"id":"file_example","object":"file"}],"has_more":false}`), 200, nil
		}
		if f.name != "model_permissions" {
			return nil, 500, nil

		}
		return []byte(body), 200, nil
	})
	families := map[string]familyResult{}
	for _, f := range r.Families {
		families[f.Name] = f
	}
	files, policy := families["files"], families["model_permissions"]
	if r.Complete || calls != 2 || !files.Selected || !files.Complete || files.Status != "complete" || files.Pages != 1 || len(files.Items) != 1 {
		t.Fatal("other family was not retained as complete")
	}
	if files.Items[0]["id"] != "file_example" {
		t.Fatal("unexpected retained file")
	}
	if !policy.Selected || policy.Complete || policy.Status != "limit_reached" || policy.Pages != 0 || len(policy.Items) != 0 {
		t.Fatal("over-limit policy was not marked incomplete")
	}
}
