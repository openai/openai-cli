package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestVectorFilesIncompleteDiscovery(t *testing.T) {
	calls := 0
	result := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"vector_store_files"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		switch path {
		case "vector_stores":
			if q.Get("after") == "" {
				return []byte(`{"object":"list","data":[{"id":"vs_a","object":"vector_store"}],"has_more":true,"last_id":"vs_a"}`), 200, nil
			}
			if q.Get("after") == "vs_a" {
				return []byte(`{"error":"private-value"}`), 403, nil
			}
		case "vector_stores/vs_a/files":
			return []byte(`{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed","attributes":{"private":"private-value"}}],"has_more":false}`), 200, nil
		}
		t.Fatalf("unexpected request %s cursor %s", path, q.Get("after"))
		return nil, 0, nil
	})
	var parent, child familyResult
	for _, f := range result.Families {
		if f.Name == "vector_stores" {
			parent = f
		}
		if f.Name == "vector_store_files" {
			child = f
		}
	}
	if result.Complete || calls != 3 || !parent.Dependency || parent.Complete || parent.Status != "permission_denied" {
		t.Fatalf("unexpected discovery: %#v calls=%d", parent, calls)
	}
	if child.Complete || child.ParentDiscovery == nil || child.ParentDiscovery.Complete || child.ParentDiscovery.Status != "permission_denied" || child.Parents == nil || len(*child.Parents) != 1 || !(*child.Parents)[0].Complete || len(child.Items) != 1 {
		t.Fatalf("unexpected child coverage: %#v", child)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private-value") {
		t.Fatalf("unexpected secret or marshal failure: %v", err)
	}
}

func TestVectorFilesSecondPageNotFound(t *testing.T) {
	parent := familyResult{Complete: true, Status: "complete", Items: []map[string]any{{"id": "vs_a"}}}
	calls, usedBytes, usedItems := 0, 0, 0
	result := collectVectorFiles(t.Context(), parent, nil, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls++
		if path != "vector_stores/vs_a/files" {
			t.Fatalf("unexpected path: %s", path)
		}
		if calls == 1 && q.Get("after") == "" {
			return []byte(`{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed"}],"has_more":true,"last_id":"file_a"}`), 200, nil
		}
		if calls == 2 && q.Get("after") == "file_a" {
			return []byte(`{"error":"private-value"}`), 404, nil
		}
		t.Fatalf("unexpected call %d cursor %q", calls, q.Get("after"))
		return nil, 0, nil
	}, &usedBytes, &usedItems)
	if result.Complete || calls != 2 || result.Parents == nil || len(*result.Parents) != 1 || (*result.Parents)[0].Status != "request_failed" || (*result.Parents)[0].HTTPStatus != 404 || (*result.Parents)[0].Pages != 1 || len(result.Items) != 1 {
		t.Fatalf("unexpected retained result: %#v calls=%d", result, calls)
	}
	data, err := json.Marshal(result)
	if err != nil || strings.Contains(string(data), "private-value") {
		t.Fatalf("unexpected secret or marshal failure: %v", err)
	}
}
