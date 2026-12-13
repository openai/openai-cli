package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

type cancelOnWrite struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.cancel()
	return n, err
}

func TestCancelDuringReportWrite(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS"} {
		t.Setenv(name, "")
	}
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		calls.Add(1)
		_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelOnWrite{cancel: cancel}
	root := &cli.Command{Name: "openai", Writer: out, ErrWriter: io.Discard, Flags: []cli.Flag{
		&cli.StringFlag{Name: "format", Value: "auto"},
		&cli.StringFlag{Name: "api-key"}, &cli.StringFlag{Name: "admin-api-key"},
		&cli.StringFlag{Name: "organization"}, &cli.StringFlag{Name: "project"},
		&cli.StringFlag{Name: "base-url"}, &cli.StringFlag{Name: "transform"},
		&cli.BoolFlag{Name: "raw-output"}, &cli.BoolFlag{Name: "debug"},
		request.NewRequestHeaderFlag(),
	}}
	root.Metadata = map[string]any{request.MTLSHTTPClientMetadata: server.Client()}
	request.ConfigureRootFlags(root)
	Register(root, Options{DefaultRequestOptions: func(*cli.Command) []option.RequestOption {
		return []option.RequestOption{option.WithBaseURL(server.URL + "/"), option.WithAPIKey("synthetic-key")}
	}})
	err := root.Run(ctx, []string{"openai", "inventory", "export", "--project-id", "proj_example", "--family", "files"})
	if calls.Load() != 1 || out.Len() == 0 {
		t.Fatalf("fixture not exercised: calls=%d bytes=%d err=%v report=%s", calls.Load(), out.Len(), err, out.String())
	}
	if err == nil {
		t.Fatal("returned success after cancellation during output")
	}
}

func TestHTTPPageBodyLimitPreservesPrior(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS"} {
		t.Setenv(name, "")
	}
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_a"}`)
			return
		}
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"file","id":"file_b","ignored":"`+strings.Repeat("x", maxPageBytes)+`"}],"has_more":false}`)
	}))
	defer server.Close()
	var out bytes.Buffer
	root := &cli.Command{Name: "openai", Writer: &out, ErrWriter: io.Discard, Flags: []cli.Flag{
		&cli.StringFlag{Name: "format", Value: "auto"},
		&cli.StringFlag{Name: "api-key"}, &cli.StringFlag{Name: "admin-api-key"},
		&cli.StringFlag{Name: "organization"}, &cli.StringFlag{Name: "project"},
		&cli.StringFlag{Name: "base-url"}, &cli.StringFlag{Name: "transform"},
		&cli.BoolFlag{Name: "raw-output"}, &cli.BoolFlag{Name: "debug"},
		request.NewRequestHeaderFlag(),
	}}
	root.Metadata = map[string]any{request.MTLSHTTPClientMetadata: server.Client()}
	request.ConfigureRootFlags(root)
	Register(root, Options{DefaultRequestOptions: func(*cli.Command) []option.RequestOption {
		return []option.RequestOption{option.WithBaseURL(server.URL + "/"), option.WithAPIKey("synthetic-key")}
	}})
	err := root.Run(context.Background(), []string{"openai", "inventory", "export", "--project-id", "proj_example", "--family", "files"})
	var got report
	if decodeErr := json.Unmarshal(out.Bytes(), &got); decodeErr != nil {
		t.Fatalf("invalid report: %v", decodeErr)
	}
	var files familyResult
	for _, f := range got.Families {
		if f.Name == "files" {
			files = f
		}
	}
	if err == nil || calls.Load() != 2 || got.Complete || files.Complete || files.Status != "limit_reached" || files.Pages != 1 || len(files.Items) != 1 {
		t.Fatalf("expected bounded partial report: calls=%d complete=%v family=%+v err=%v", calls.Load(), got.Complete, files, err)
	}
}
