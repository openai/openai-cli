package inventory

import (
	"context"
	"net/url"
	"testing"
)

func TestVectorFilesEmptyDiscovery(t *testing.T) {
	cases := []struct {
		name           string
		parentComplete bool
		parentStatus   string
		wantStatus     string
	}{
		{"complete", true, "complete", "complete"},
		{"denied", false, "permission_denied", "parent_discovery_incomplete"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := familyResult{Complete: tc.parentComplete, Status: tc.parentStatus, Items: []map[string]any{}}
			calls, usedBytes, usedItems := 0, 0, 0
			got := collectVectorFiles(context.Background(), parent, nil, func(context.Context, family, string, url.Values) ([]byte, int, error) {
				calls++
				return nil, 0, nil
			}, &usedBytes, &usedItems)
			if calls != 0 || got.Complete != tc.parentComplete || got.Status != tc.wantStatus {
				t.Fatalf("unexpected result: %#v calls=%d", got, calls)
			}
			if got.ParentDiscovery == nil || got.ParentDiscovery.Complete != tc.parentComplete || got.ParentDiscovery.Status != tc.parentStatus {
				t.Fatalf("unexpected discovery: %#v", got.ParentDiscovery)
			}
			if got.Parents == nil || len(*got.Parents) != 0 || got.UnattemptedParents == nil || *got.UnattemptedParents != 0 || len(got.Items) != 0 {
				t.Fatalf("unexpected empty coverage: %#v", got)
			}
		})
	}
}
