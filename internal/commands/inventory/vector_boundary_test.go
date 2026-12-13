package inventory

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"testing"
)

func TestVectorFilesCancelledBeforeTraversal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{}}
	calls, usedBytes, usedItems := 0, 0, 0
	got := collectVectorFiles(ctx, parent, nil, func(context.Context, family, string, url.Values) ([]byte, int, error) {
		calls++
		return nil, 200, nil
	}, &usedBytes, &usedItems)
	if got.Complete || got.Status != "cancelled" || calls != 0 {
		t.Fatalf("unexpected canceled result: %#v, calls=%d", got, calls)
	}
}

func TestVectorFilesAttemptBudget(t *testing.T) {
	for _, count := range []int{maxVectorFileReadAttempts, maxVectorFileReadAttempts + 1} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{}}
			for i := 0; i < count; i++ {
				parent.Items = append(parent.Items, map[string]any{"id": fmt.Sprintf("vs_%d", i)})
			}
			calls, usedBytes, usedItems := 0, 0, 0
			got := collectVectorFiles(t.Context(), parent, nil, func(context.Context, family, string, url.Values) ([]byte, int, error) {
				calls++
				return []byte(`{"object":"list","data":[],"has_more":false}`), 200, nil
			}, &usedBytes, &usedItems)
			if got.UnattemptedParents == nil || got.Parents == nil {
				t.Fatalf("missing coverage: %#v", got)
			}
			if count == maxVectorFileReadAttempts {
				if !got.Complete || calls != count || *got.UnattemptedParents != 0 || len(*got.Parents) != count {
					t.Fatalf("unexpected exact-bound result: %#v calls=%d", got, calls)
				}
			} else {
				if got.Complete || got.Status != "limit_reached" || calls != maxVectorFileReadAttempts || *got.UnattemptedParents != 1 || len(*got.Parents) != maxVectorFileReadAttempts {
					t.Fatalf("unexpected limit result: %#v calls=%d", got, calls)
				}
			}
		})
	}
}

func TestVectorFilesFailedReadAttemptBudget(t *testing.T) {
	const budget = 1000 // The documented limit includes unsuccessful reads.
	for _, tc := range []struct {
		name, status string
		unattempted  int
	}{
		{"exact", "incomplete", 0},
		{"one over", "limit_reached", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parent := familyResult{Complete: true, Status: "complete"}
			for i := 0; i < budget+tc.unattempted; i++ {
				parent.Items = append(parent.Items, map[string]any{"id": fmt.Sprintf("vs_%d", i)})
			}
			calls, usedBytes, usedItems := 0, 0, 0
			got := collectVectorFiles(t.Context(), parent, nil, func(_ context.Context, _ family, path string, q url.Values) ([]byte, int, error) {
				if calls >= budget || path != fmt.Sprintf("vector_stores/vs_%d/files", calls) || q.Encode() != "limit=100" {
					t.Fatalf("unexpected child request at attempt %d", calls+1)
				}
				calls++
				return nil, 0, io.ErrUnexpectedEOF
			}, &usedBytes, &usedItems)
			if calls != budget || got.Complete || got.Status != tc.status || got.Parents == nil || len(*got.Parents) != budget ||
				got.UnattemptedParents == nil || *got.UnattemptedParents != tc.unattempted {
				t.Fatalf("incorrect failed-read coverage after %d attempts, status %s", calls, got.Status)
			}
			if got.Pages != 0 || len(got.Items) != 0 || usedBytes != 0 || usedItems != 0 {
				t.Fatal("failed reads without a response contributed data")
			}
			for i, result := range *got.Parents {
				want := vectorParentResult{ID: fmt.Sprintf("vs_%d", i), Status: "request_failed"}
				if result != want {
					t.Fatalf("unexpected parent result at attempt %d", i+1)
				}
			}
		})
	}
}

func TestVectorFilesCancelDuringTraversal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{{"id": "vs_a"}, {"id": "vs_b"}}}
	calls, usedBytes, usedItems := 0, 0, 0
	got := collectVectorFiles(ctx, parent, nil, func(_ context.Context, _ family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if path != "vector_stores/vs_a/files" {
			t.Fatalf("unexpected path %s", path)
		}
		if calls == 1 && q.Get("after") == "" {
			return []byte(`{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":true,"last_id":"file_a"}`), 200, nil
		}
		if calls == 2 && q.Get("after") == "file_a" {
			cancel()
			return nil, 0, context.Canceled
		}
		t.Fatalf("unexpected call %d cursor %q", calls, q.Get("after"))
		return nil, 0, nil
	}, &usedBytes, &usedItems)
	if got.Complete || got.Status != "cancelled" || calls != 2 || got.UnattemptedParents == nil || *got.UnattemptedParents != 1 || got.Parents == nil || len(*got.Parents) != 1 {
		t.Fatalf("unexpected cancellation coverage: %#v calls=%d", got, calls)
	}
	p := (*got.Parents)[0]
	if p.ID != "vs_a" || p.Complete || p.Status != "cancelled" || p.Pages != 1 || p.Items != 1 || len(got.Items) != 1 {
		t.Fatalf("unexpected retained page: %#v", got)
	}
}
