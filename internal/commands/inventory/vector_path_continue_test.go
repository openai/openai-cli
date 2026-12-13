package inventory

import (
	"context"
	"net/url"
	"testing"
)

func TestVectorFileDotParentsContinue(t *testing.T) {
	parent := familyResult{Complete: true, Status: "complete", Pages: 1, Items: []map[string]any{{"id": "."}, {"id": ".."}, {"id": "vs.name"}}}
	var calls []string
	usedBytes, usedItems := 0, 0
	r := collectVectorFiles(t.Context(), parent, nil, func(_ context.Context, _ family, path string, _ url.Values) ([]byte, int, error) {
		calls = append(calls, path)
		return []byte(`{"object":"list","data":[],"has_more":false}`), 200, nil
	}, &usedBytes, &usedItems)
	if len(calls) != 1 || calls[0] != "vector_stores/vs.name/files" {
		t.Fatalf("unexpected child reads: %v", calls)
	}
	if r.Complete || r.Status != "incomplete" || r.Parents == nil || r.UnattemptedParents == nil {
		t.Fatalf("unexpected result: %#v", r)
	}
	parents := *r.Parents
	if len(parents) != 3 || *r.UnattemptedParents != 0 {
		t.Fatalf("unexpected parent accounting: %#v", r)
	}
	if parents[0].Status != "invalid_page" || parents[1].Status != "invalid_page" || !parents[2].Complete || parents[2].Status != "complete" {
		t.Fatalf("unexpected parent outcomes: %#v", parents)
	}
}
