package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInventoryStopsAtPageBudget(t *testing.T) {
	calls := 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files"}, nil, func(_ context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		id := fmt.Sprintf("file_%d", calls)
		body := fmt.Sprintf(`{"object":"list","data":[{"object":"file","id":%q}],"has_more":%t,"last_id":%q}`, id, calls <= 1000, id)
		return []byte(body), 200, nil
	})
	var files familyResult
	for _, f := range r.Families {
		if f.Name == "files" {
			files = f
		}
	}
	if calls != 1000 || r.Complete || files.Complete || files.Status != "limit_reached" || files.Pages != 1000 || len(files.Items) != 1000 {
		t.Fatalf("expected bounded partial inventory: calls=%d complete=%v family=%s pages=%d items=%d", calls, r.Complete, files.Status, files.Pages, len(files.Items))
	}
}

func TestReadWithinDeadline(t *testing.T) {
	c := collector{read: fixtureResponse(func(ctx context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		<-ctx.Done()
		return []byte("private"), 0, ctx.Err()
	})}
	page, _, err := c.readWithin(t.Context(), 20*time.Millisecond, family{}, "", "", nil)
	if !errors.Is(err, context.DeadlineExceeded) || len(page.items) != 0 {
		t.Fatalf("expected a bounded deadline without a body: err=%v page=%v", err, page)
	}
}

func TestInventoryTimeoutKeepsPriorPages(t *testing.T) {
	calls := 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files", "vector_stores"}, nil, func(_ context.Context, f family, _ string, _ url.Values) ([]byte, int, error) {
		if f.name == "vector_stores" {
			return []byte(`{"object":"list","data":[],"has_more":false}`), 200, nil
		}
		calls++
		if calls == 1 {
			return []byte(`{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_a"}`), 200, nil
		}
		return nil, 0, context.DeadlineExceeded
	})
	var files, vectors familyResult
	for _, f := range r.Families {
		if f.Name == "files" {
			files = f
		}
		if f.Name == "vector_stores" {
			vectors = f
		}
	}
	if r.Complete || files.Status != "timed_out" || files.Pages != 1 || len(files.Items) != 1 || !vectors.Complete {
		t.Fatalf("expected retained page and other family: files=%+v vectors=%+v", files, vectors)
	}
}

func TestInventoryCompletesOnLastAllowedPage(t *testing.T) {
	calls := 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files"}, nil, func(_ context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		id := fmt.Sprintf("file_%d", calls)
		return []byte(fmt.Sprintf(`{"object":"list","data":[{"object":"file","id":%q}],"has_more":%t,"last_id":%q}`, id, calls < maxPagesPerFamily, id)), 200, nil
	})
	if calls != maxPagesPerFamily || !r.Complete {
		t.Fatalf("final allowed page should complete: calls=%d complete=%v", calls, r.Complete)
	}
}

func TestInventoryLargeResponsesAcrossFamilies(t *testing.T) {
	padding := strings.Repeat("x", (4<<20)-256)
	calls, fileCalls := 0, 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files", "vector_stores"}, nil, func(_ context.Context, f family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		id, object, more := "vs_0", "vector_store", false
		if f.name == "files" {
			fileCalls++
			id, object, more = fmt.Sprintf("file_%d", fileCalls), "file", fileCalls < 16
		}
		body := []byte(fmt.Sprintf(`{"object":"list","data":[{"object":%q,"id":%q,"padding":%q}],"has_more":%t,"last_id":%q}`, object, id, padding, more, id))
		return body, 200, nil
	})
	var files, vectors familyResult
	for _, f := range r.Families {
		if f.Name == "files" {
			files = f
		}
		if f.Name == "vector_stores" {
			vectors = f
		}
	}
	if !r.Complete || calls != 17 || !files.Complete || files.Pages != 16 || len(files.Items) != 16 || !vectors.Complete || vectors.Pages != 1 || len(vectors.Items) != 1 {
		t.Fatalf("unexpected large response result: calls=%d files=%+v vectors=%+v", calls, files, vectors)
	}
}

func TestInventoryTotalItemBoundaryAcrossFamilies(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"object":"list","data":[`)
	for i := 0; i < maxTotalItems; i++ {
		if i != 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"object":"file","id":"file_%06d"}`, i)
	}
	b.WriteString(`],"has_more":false}`)
	page := []byte(b.String())
	calls := 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files", "vector_stores"}, nil, func(_ context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		return page, 200, nil
	})
	var files, vectors familyResult
	for _, f := range r.Families {
		if f.Name == "files" {
			files = f
		}
		if f.Name == "vector_stores" {
			vectors = f
		}
	}
	if r.Complete || calls != 1 || !files.Complete || files.Pages != 1 || len(files.Items) != maxTotalItems || vectors.Status != "limit_reached" || vectors.Pages != 0 {
		t.Fatalf("item boundary: complete=%t calls=%d file_count=%d file_complete=%t vector_status=%s", r.Complete, calls, len(files.Items), files.Complete, vectors.Status)
	}
}
