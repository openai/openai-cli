package inventory

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
)

func TestVectorStoreFilesFanoutPartial(t *testing.T) {
	calls := []string{}
	r := collect(t.Context(), scope{ProjectID: "proj_example"}, []string{"vector_store_files"}, []string{"private-value"}, func(ctx context.Context, f family, path string, q url.Values) ([]byte, int, error) {
		calls = append(calls, path)
		if f.admin || q.Get("limit") != "100" || q.Get("after") != "" {
			t.Fatalf("unexpected request configuration for %s", path)
		}
		switch path {
		case "vector_stores":
			return []byte(`{"object":"list","data":[{"id":"vs_a","object":"vector_store"},{"id":"vs_b","object":"vector_store"}],"has_more":false}`), 200, nil
		case "vector_stores/vs_a/files":
			return []byte(`{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":2,"created_at":1,"status":"completed","attributes":{"private":"private-value"},"last_error":null}],"has_more":false}`), 200, nil
		case "vector_stores/vs_b/files":
			return []byte(`{"error":"private-value"}`), 403, nil
		default:
			t.Fatalf("unexpected path %s", path)
			return nil, 0, nil
		}
	})
	if r.Complete || strings.Join(calls, ",") != "vector_stores,vector_stores/vs_a/files,vector_stores/vs_b/files" {
		t.Fatalf("unexpected completeness or calls: complete=%v calls=%v", r.Complete, calls)
	}
	var child *familyResult
	for i := range r.Families {
		if r.Families[i].Name == "vector_store_files" {
			child = &r.Families[i]
		}
	}
	if child == nil || !child.Selected || child.Complete || len(child.Items) != 1 {
		t.Fatalf("unexpected child family: %#v", child)
	}
	encoded, err := json.Marshal(child)
	if err != nil || strings.Contains(string(encoded), "private-value") {
		t.Fatalf("private data or marshal error: %s %v", encoded, err)
	}
	var details struct {
		ParentDiscovery struct {
			Complete bool   `json:"complete"`
			Status   string `json:"status"`
			Pages    int    `json:"pages"`
		} `json:"parent_discovery"`
		Parents []struct {
			ID         string `json:"id"`
			Complete   bool   `json:"complete"`
			Status     string `json:"status"`
			Pages      int    `json:"pages"`
			Items      int    `json:"items"`
			HTTPStatus int    `json:"http_status"`
		} `json:"parents"`
		Unattempted int `json:"unattempted_parents"`
	}
	if err := json.Unmarshal(encoded, &details); err != nil {
		t.Fatal(err)
	}
	if !details.ParentDiscovery.Complete || details.ParentDiscovery.Status != "complete" || details.ParentDiscovery.Pages != 1 || len(details.Parents) != 2 || details.Unattempted != 0 {
		t.Fatalf("unexpected coverage: %#v", details)
	}
	if details.Parents[0].ID != "vs_a" || !details.Parents[0].Complete || details.Parents[0].Pages != 1 || details.Parents[0].Items != 1 || details.Parents[1].ID != "vs_b" || details.Parents[1].Status != "permission_denied" || details.Parents[1].HTTPStatus != 403 {
		t.Fatalf("unexpected per-parent outcomes: %#v", details.Parents)
	}
}
