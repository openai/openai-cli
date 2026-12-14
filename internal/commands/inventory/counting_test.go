package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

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

func runFileExport(t *testing.T, ctx context.Context, client *http.Client, baseURL string, out io.Writer) error {
	t.Helper()
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_ORG_ID", "OPENAI_PROJECT_ID", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS"} {
		t.Setenv(name, "")
	}
	root := &cli.Command{Name: "openai", Writer: out, ErrWriter: io.Discard, Flags: []cli.Flag{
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
		return []option.RequestOption{option.WithBaseURL(baseURL), option.WithAPIKey("synthetic-key")}
	}})
	return root.Run(ctx, []string{"openai", "inventory", "export", "--project-id", "proj_example", "--only", "files"})
}

func TestSDKInventoryResponseBody(t *testing.T) {
	const valid = `{"object":"list","data":[{"object":"file","id":"file_a","filename":"私🔑"}],"has_more":false}`
	for _, tc := range []struct {
		name   string
		status int
		reader io.Reader
		want   string
	}{
		{"split UTF-8", 200, iotest.OneByteReader(strings.NewReader(valid)), "complete"},
		{"invalid UTF-8", 200, strings.NewReader(strings.Replace(valid, "私", "\xff", 1)), "invalid_page"},
		{"malformed prefix", 200, strings.NewReader(strings.Repeat("x", 8<<20)), "invalid_page"},
		{"failed final read", 200, io.MultiReader(strings.NewReader(valid), iotest.ErrReader(io.ErrUnexpectedEOF)), "request_failed"},
		{"denied", 403, strings.NewReader("private"), "permission_denied"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &countingBody{Reader: tc.reader}
			client := &http.Client{Transport: countingTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.URL.Path != "/files" {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				return &http.Response{StatusCode: tc.status, Status: http.StatusText(tc.status), Header: make(http.Header), Body: body, Request: r}, nil
			})}
			var out bytes.Buffer
			err := runFileExport(t, t.Context(), client, "https://example.invalid/", &out)
			var got report
			if decodeErr := json.Unmarshal(out.Bytes(), &got); decodeErr != nil {
				t.Fatalf("invalid report: %v", decodeErr)
			}
			files := selectedResult(t, got, "files")
			complete := tc.want == "complete"
			if (err == nil) != complete || got.Complete != complete || files.Status != tc.want || !body.closed ||
				(tc.status == 403 && body.n != 0) || (tc.status == 200 && (body.n == 0 || body.n >= 8<<20)) ||
				(!complete && (files.Pages != 0 || len(files.Items) != 0)) || (complete && len(files.Items) != 1) {
				t.Fatalf("bytes=%d closed=%v complete=%v family=%+v err=%v", body.n, body.closed, got.Complete, files, err)
			}
		})
	}
}
