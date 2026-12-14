package inventory

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

func TestSDKStalledBodyDeadline(t *testing.T) {
	started := make(chan string, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()
	client := openai.NewClient(option.WithBaseURL(server.URL+"/"), option.WithAPIKey("synthetic-key"), option.WithHTTPClient(server.Client()), option.WithMaxRetries(0))
	c := collector{read: func(ctx context.Context, _ family, path string, _ url.Values) (*http.Response, error) {
		var response *http.Response
		err := client.Get(ctx, path, nil, &response)
		return response, err
	}}
	page, _, err := c.readWithin(t.Context(), time.Second, testFamily("files"), "proj_example", "files", nil)
	select {
	case path := <-started:
		if path != "/files" {
			t.Fatalf("unexpected path %q", path)
		}
	default:
		t.Fatal("fixture was not reached")
	}
	if !errors.Is(err, context.DeadlineExceeded) || len(page.items) != 0 {
		t.Fatalf("expected deadline and no partial body: err=%v page=%v", err, page)
	}
}
