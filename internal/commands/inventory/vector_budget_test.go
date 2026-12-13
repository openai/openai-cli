package inventory

import (
	"context"
	"net/url"
	"testing"
)

func TestVectorFilesSharedBudgetBoundaries(t *testing.T) {
	one := `{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":false}`
	two := `{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"},{"id":"file_b","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":false}`
	cases := []struct {
		name, body   string
		bytes, items int
		accepted     bool
	}{
		{"items_exact", one, 0, maxTotalItems - 1, true},
		{"items_over", two, 0, maxTotalItems - 1, false},
		{"bytes_exact", one, maxTotalPageBytes - len(one), 0, true},
		{"bytes_over", one, maxTotalPageBytes - len(one) + 1, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{{"id": "vs_a"}, {"id": "vs_b"}}}
			calls := 0
			c := collector{usedBytes: tc.bytes, usedItems: tc.items, read: func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
				calls++
				if path != "vector_stores/vs_a/files" || calls != 1 {
					t.Fatalf("unexpected read %d: %s", calls, path)
				}
				return []byte(tc.body), 200, nil
			}}
			got := c.vectorFiles(t.Context(), parent)
			if got.Complete || got.Status != "limit_reached" || calls != 1 || got.UnattemptedParents == nil || *got.UnattemptedParents != 1 || got.Parents == nil || len(*got.Parents) != 1 {
				t.Fatalf("unexpected coverage: %#v calls=%d", got, calls)
			}
			p := (*got.Parents)[0]
			if tc.accepted {
				if !p.Complete || p.Status != "complete" || p.Pages != 1 || len(got.Items) != 1 {
					t.Fatalf("expected retained page: %#v", got)
				}
			} else {
				if p.Complete || p.Status != "limit_reached" || p.Pages != 0 || len(got.Items) != 0 {
					t.Fatalf("expected withheld page: %#v", got)
				}
			}
		})
	}
}
