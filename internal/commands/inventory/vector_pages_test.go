package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestVectorFilesRejectInvalidLaterPages(t *testing.T) {
	cases := map[string]string{
		"duplicate_id":       `{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed","attributes":{"private":"private-value"}}],"has_more":false}`,
		"null_usage":         `{"object":"list","data":[{"id":"file_b","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":null,"created_at":1,"status":"completed","attributes":{"private":"private-value"}}],"has_more":false}`,
		"null_created":       `{"object":"list","data":[{"id":"file_b","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":null,"status":"completed","attributes":{"private":"private-value"}}],"has_more":false}`,
		"wrong_parent":       `{"object":"list","data":[{"id":"file_b","object":"vector_store.file","vector_store_id":"vs_other","usage_bytes":2,"created_at":1,"status":"completed","attributes":{"private":"private-value"}}],"has_more":false}`,
		"empty_continuation": `{"object":"list","data":[],"has_more":true,"last_id":"file_b","private":"private-value"}`,
		"duplicate_key":      `{"object":"list","object":"list","data":[],"has_more":false,"private":"private-value"}`,
	}
	for name, second := range cases {
		t.Run(name, func(t *testing.T) {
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
					return []byte(second), 200, nil
				}
				t.Fatalf("unexpected call %d cursor %q", calls, q.Get("after"))
				return nil, 0, nil
			}, &usedBytes, &usedItems)
			if calls != 2 || result.Complete || result.Status != "incomplete" || result.Parents == nil || len(*result.Parents) != 1 {
				t.Fatalf("unexpected result: %#v calls=%d", result, calls)
			}
			store := (*result.Parents)[0]
			if store.Complete || store.Status != "invalid_page" || store.Pages != 1 || store.Items != 1 ||
				usedItems != 1 || result.Pages != 1 || len(result.Items) != 1 || result.Items[0]["id"] != "file_a" {
				t.Fatalf("invalid page changed retained results: %#v, %#v", store, result.Items)
			}
			data, err := json.Marshal(result)
			if err != nil || strings.Contains(string(data), "private-value") {
				t.Fatalf("unexpected secret or marshal failure: %v", err)
			}
		})
	}
}
