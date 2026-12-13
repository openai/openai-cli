package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

type countingBody struct {
	io.Reader
	n      int
	closed bool
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.Reader.Read(p)
	b.n += n
	return n, err
}

func (b *countingBody) Close() error { b.closed = true; return nil }

type countingTransport func(*http.Request) (*http.Response, error)

func (f countingTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSDKBodyReadIsBounded(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS"} {
		t.Setenv(name, "")
	}
	body := &countingBody{Reader: strings.NewReader(strings.Repeat("x", maxPageBytes*2))}
	client := &http.Client{Transport: countingTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: make(http.Header), Body: body, Request: r}, nil
	})}
	var out bytes.Buffer
	root := &cli.Command{Name: "openai", Writer: &out, ErrWriter: io.Discard, Flags: []cli.Flag{
		&cli.StringFlag{Name: "format", Value: "auto"},
		&cli.StringFlag{Name: "api-key"}, &cli.StringFlag{Name: "admin-api-key"},
		&cli.StringFlag{Name: "organization"}, &cli.StringFlag{Name: "project"},
		&cli.StringFlag{Name: "base-url"}, &cli.StringFlag{Name: "transform"},
		&cli.BoolFlag{Name: "raw-output"}, &cli.BoolFlag{Name: "debug"},
		request.NewRequestHeaderFlag(),
	}}
	root.Metadata = map[string]any{request.MTLSHTTPClientMetadata: client}
	request.ConfigureRootFlags(root)
	Register(root, Options{DefaultRequestOptions: func(*cli.Command) []option.RequestOption {
		return []option.RequestOption{option.WithBaseURL("https://example.invalid/"), option.WithAPIKey("synthetic-key")}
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
	if err == nil || got.Complete || files.Status != "limit_reached" || body.n != maxPageBytes+1 || !body.closed {
		t.Fatalf("body bound failed: bytes=%d closed=%v complete=%v family=%+v err=%v", body.n, body.closed, got.Complete, files, err)
	}
}
