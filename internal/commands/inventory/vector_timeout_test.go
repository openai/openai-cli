package inventory

import (
	"context"
	"net/url"
	"testing"
)

func TestVectorFilesTimeoutContinues(t *testing.T) {
	parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{{"id": "vs_a"}, {"id": "vs_b"}}}
	calls, usedBytes, usedItems := 0, 0, 0
	result := collectVectorFiles(t.Context(), parent, nil, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		switch calls {
		case 1:
			if path != "vector_stores/vs_a/files" || q.Get("after") != "" {
				t.Fatalf("unexpected first read: %s %v", path, q)
			}
			return []byte(`{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":true,"last_id":"file_a"}`), 200, nil
		case 2:
			if path != "vector_stores/vs_a/files" || q.Get("after") != "file_a" {
				t.Fatalf("unexpected second read: %s %v", path, q)
			}
			return nil, 0, context.DeadlineExceeded
		case 3:
			if path != "vector_stores/vs_b/files" || q.Get("after") != "" {
				t.Fatalf("unexpected third read: %s %v", path, q)
			}
			return []byte(`{"object":"list","data":[{"id":"file_b","object":"vector_store.file","vector_store_id":"vs_b","usage_bytes":3,"created_at":1,"status":"completed"}],"has_more":false}`), 200, nil
		default:
			t.Fatalf("unexpected read %d", calls)
			return nil, 0, nil
		}
	}, &usedBytes, &usedItems)
	if result.Complete || result.Status != "incomplete" || calls != 3 || result.Parents == nil || len(*result.Parents) != 2 || result.UnattemptedParents == nil || *result.UnattemptedParents != 0 || len(result.Items) != 2 {
		t.Fatalf("unexpected aggregate result: %#v, calls=%d", result, calls)
	}
	first, second := (*result.Parents)[0], (*result.Parents)[1]
	if first.Complete || first.Status != "timed_out" || first.Pages != 1 || first.Items != 1 || !second.Complete || second.Status != "complete" || second.Pages != 1 || second.Items != 1 {
		t.Fatalf("unexpected per-store results: %#v", *result.Parents)
	}
}
