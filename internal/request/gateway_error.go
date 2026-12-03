package request

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
)

// GatewayErrorEnvelope lets the SDK retain the HTTP error when a gateway uses
// a string-valued error alongside error_description. The SDK normally decodes
// the object inside "error" and returns only the decoding failure for a string.
func GatewayErrorEnvelope(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err == nil && res != nil && res.StatusCode >= 400 && res.Body != nil && res.Body != http.NoBody {
		res.Body = &gatewayErrorBody{ReadCloser: res.Body}
	}
	return res, err
}

type gatewayErrorBody struct {
	io.ReadCloser
	reader io.Reader
}

func (b *gatewayErrorBody) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	// The SDK closes retry responses without reading them. Only inspect the
	// final error body, when the SDK itself reads it for decoding.
	if b.reader == nil {
		reader := bufio.NewReader(b.ReadCloser)
		if _, err := reader.Peek(1); err != nil {
			return 0, err
		}
		// The normal API envelope starts with an object-valued error. Stream
		// it directly, even if its fields extend past this first buffer.
		prefix, _ := reader.Peek(reader.Buffered())
		if gjson.GetBytes(prefix, "error").IsObject() {
			b.reader = reader
			return b.reader.Read(p)
		}
		data, err := io.ReadAll(reader)
		if err != nil {
			return 0, err
		}
		b.reader = bytes.NewReader(data)
		if code := gjson.GetBytes(data, "error"); code.Type == gjson.String && gjson.ValidBytes(data) {
			if recognizedGatewayError(code.Str) || gjson.GetBytes(data, "error_description").Type == gjson.String || gjson.GetBytes(data, "error_uri").Type == gjson.String {
				// Expose the gateway's structured fields, including extensions,
				// through the SDK's normal error formatting and selection.
				b.reader = io.MultiReader(strings.NewReader(`{"error":`), b.reader, strings.NewReader("}"))
			} else {
				// A lone string can contain arbitrary private prose. Retain the
				// real HTTP metadata and the existing safe no-details fallback.
				b.reader = strings.NewReader(`{"error":{}}`)
			}
		}
	}
	return b.reader.Read(p)
}

// OAuth endpoints may return just the registered error code. A bare arbitrary
// string is not sufficient evidence that its value is safe structured data.
func recognizedGatewayError(code string) bool {
	switch code {
	case "invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
		"unsupported_grant_type", "unsupported_response_type", "invalid_scope",
		"invalid_token", "insufficient_scope", "access_denied", "server_error",
		"temporarily_unavailable":
		return true
	}
	return false
}
