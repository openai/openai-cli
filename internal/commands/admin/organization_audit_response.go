package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/openai/openai-go/v4/packages/respjson"
	"golang.org/x/text/encoding"
	"golang.org/x/text/transform"
)

// Some responses include an optional project_id. An explicit contradiction
// cannot establish either a finding or an empty list for the requested project.
func auditProjectMatches(projectID string, fields map[string]respjson.Field) bool {
	raw := fields["project_id"].Raw()
	if projectID == "" || raw == respjson.Omitted {
		return true
	}
	var id string
	return json.Unmarshal([]byte(raw), &id) == nil && id == projectID
}

// Empty data must come from a list, even if the server returns HTTP 200.
// Earlier responses omitted object. An explicit error cannot prove absence.
func validAuditList(projectID string, more respjson.Field, fields map[string]respjson.Field) bool {
	if !auditBool(more) || !auditProjectMatches(projectID, fields) {
		return false
	}
	if raw := fields["error"].Raw(); raw != respjson.Omitted && raw != respjson.Null {
		return false
	}
	raw := fields["object"].Raw()
	var kind string
	return raw == respjson.Omitted || json.Unmarshal([]byte(raw), &kind) == nil && kind == "list"
}

func validAuditCursorPage[T any](projectID string, page *pagination.ConversationCursorPage[T]) bool {
	if page == nil || !page.JSON.Data.Valid() || !validAuditList(projectID, page.JSON.HasMore, page.JSON.ExtraFields) {
		return false
	}
	// A completed empty list cannot contain a record ID or continuation.
	return len(page.Data) > 0 || page.HasMore || noAuditCursors(page.JSON.LastID, page.JSON.ExtraFields["first_id"], page.JSON.ExtraFields["next"])
}

func noAuditCursors(fields ...respjson.Field) bool {
	for _, field := range fields {
		if raw := field.Raw(); raw != respjson.Omitted && raw != respjson.Null {
			return false
		}
	}
	return true
}

// The SDK can coerce numbers to booleans and strings during decoding.
func auditBool(field respjson.Field) bool {
	return field.Valid() && (field.Raw() == "true" || field.Raw() == "false")
}

func auditString(field respjson.Field) bool {
	return field.Valid() && strings.HasPrefix(field.Raw(), `"`)
}

var errInvalidAuditPage = errors.New("invalid audit page")

// The SDK decodes only the first JSON value. Check the same stream for
// duplicate fields and trailing data without buffering a second page.
// The SDK reads the original body, so it still receives transport errors
// returned with the last bytes of a syntactically complete JSON object.
type auditPageBody struct {
	io.ReadCloser
	writer  *io.PipeWriter
	done    chan struct{}
	invalid bool
}

func auditListBody(ctx context.Context, source io.ReadCloser) io.ReadCloser {
	reader, writer := io.Pipe()
	body := &auditPageBody{ReadCloser: source, writer: writer, done: make(chan struct{})}
	go func() {
		defer close(body.done)
		defer reader.Close()
		input := transform.NewReader(reader, encoding.UTF8Validator)
		body.invalid = requestflag.ValidateSingleJSON(ctx, input) != nil
	}()
	return body
}

func (b *auditPageBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		if _, writeErr := b.writer.Write(p[:n]); writeErr != nil {
			return n, errInvalidAuditPage
		}
	}
	if err == io.EOF {
		b.finish()
		if b.invalid {
			return n, errInvalidAuditPage
		}
	}
	return n, err
}

func (b *auditPageBody) finish() {
	_ = b.writer.Close()
	<-b.done
}

func (b *auditPageBody) Close() error {
	// The SDK can discard a response before reading it, for example on retry.
	b.finish()
	return b.ReadCloser.Close()
}

// Only a complete GET can establish inventory. Keep the SDK's error handling
// for 4xx/5xx and the usual 2xx responses for cleanup writes.
func checkAuditStatus(r *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(r)
	if err != nil || res == nil || res.StatusCode >= 400 {
		return res, err
	}
	status := res.StatusCode
	if r.Method == http.MethodGet && res.Request != nil && res.Request.Response != nil {
		// The HTTP client followed a redirect. The final list belongs to another request.
		status = res.Request.Response.StatusCode
	}
	if status == http.StatusOK || r.Method != http.MethodGet && status >= 200 && status < 300 {
		return res, nil
	}
	if res.Body != nil {
		_ = res.Body.Close()
	}
	// Retain the response so the SDK does not treat this as a lost connection.
	return res, &openai.Error{StatusCode: status, Request: r, Response: res}
}
