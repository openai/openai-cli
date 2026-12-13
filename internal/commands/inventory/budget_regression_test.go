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

func TestInventoryRejectsOversizedPage(t *testing.T) {
	calls := 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files"}, nil, func(_ context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		if calls == 1 {
			return []byte(`{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_a"}`), 200, nil
		}
		body := `{"object":"list","data":[{"object":"file","id":"file_b","ignored":"` + strings.Repeat("x", 4*1024*1024) + `"}],"has_more":false,"last_id":"file_b"}`
		return []byte(body), 200, nil
	})
	var files familyResult
	for _, f := range r.Families {
		if f.Name == "files" {
			files = f
		}
	}
	if calls != 2 || r.Complete || files.Complete || files.Status != "limit_reached" || files.Pages != 1 || len(files.Items) != 1 {
		t.Fatalf("expected prior page and size limit: calls=%d complete=%v family=%s pages=%d items=%d", calls, r.Complete, files.Status, files.Pages, len(files.Items))
	}
}

func TestReadWithinDeadline(t *testing.T) {
	body, _, err := readWithin(context.Background(), 20*time.Millisecond, family{}, "", nil, func(ctx context.Context, _ family, _ string, _ url.Values) ([]byte, int, error) {
		<-ctx.Done()
		return []byte("private"), 0, ctx.Err()
	})
	if !errors.Is(err, context.DeadlineExceeded) || len(body) != 0 {
		t.Fatalf("expected a bounded deadline without a body: err=%v body=%q", err, body)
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

func TestInventoryTotalByteBudgetAcrossFamilies(t *testing.T) {
	padding := strings.Repeat("x", maxPageBytes-256)
	calls, fileCalls := 0, 0
	r := collect(context.Background(), scope{ProjectID: "proj_example"}, []string{"files", "vector_stores"}, nil, func(_ context.Context, f family, _ string, _ url.Values) ([]byte, int, error) {
		calls++
		id, object, more := "vs_0", "vector_store", false
		if f.name == "files" {
			fileCalls++
			id, object, more = fmt.Sprintf("file_%d", fileCalls), "file", fileCalls < 16
		}
		body := []byte(fmt.Sprintf(`{"object":"list","data":[{"object":%q,"id":%q,"padding":%q}],"has_more":%t,"last_id":%q}`, object, id, padding, more, id))
		if len(body) > maxPageBytes {
			t.Fatal("fixture exceeds page limit")
		}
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
	if r.Complete || calls != 17 || !files.Complete || files.Pages != 16 || len(files.Items) != 16 || vectors.Status != "limit_reached" || vectors.Pages != 0 {
		t.Fatalf("unexpected aggregate budget result: calls=%d files=%+v vectors=%+v", calls, files, vectors)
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
	if len(page) > maxPageBytes {
		t.Fatal("fixture exceeds page limit")
	}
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
