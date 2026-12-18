package debugmiddleware

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// redactResponse clones the response and redacts sensitive headers for logging.
func (m *RequestLogger) redactResponse(resp *http.Response, original *http.Request) *http.Response {
	redacted := *resp
	// DumpResponse derives the standard reason from StatusCode when Status is empty.
	redacted.Status = ""
	inputs := collectHeaderInputs(m.sensitiveHeaders, original, resp.Request)
	redacted.Header = m.redactResponseHeaders(resp.Header, inputs)
	redacted.Trailer = m.redactResponseHeaders(resp.Trailer, inputs)
	// DumpResponse builds Content-Length from the field, even without a header.
	// Use the same unknown-length state as a decoded body so net/http does not
	// invent a Connection: close header on the diagnostic copy.
	if resp.ContentLength >= 0 && m.privateContentLength(&redacted, inputs.private) {
		redacted.ContentLength = -1
		redacted.Uncompressed = true
	}

	return &redacted
}

func (m *RequestLogger) privateContentLength(resp *http.Response, private []string) bool {
	// A transport can supply the length without a header or use noncanonical keys.
	if isSensitiveHeader(m.sensitiveHeaders, "Content-Length") ||
		m.reflectsCredential(strconv.FormatInt(resp.ContentLength, 10), private) {
		return true
	}
	for name, values := range resp.Header {
		if strings.EqualFold(name, "Content-Length") && slices.Contains(values, redactedPlaceholder) {
			return true
		}
	}
	return false
}

func (m *RequestLogger) redactResponseHeaders(headers http.Header, inputs headerInputs) http.Header {
	redactedHeaders := m.redactHeaders(headers)

	// Keep only operational response metadata. Unknown headers and trailers may
	// contain credentials even when their names were not supplied in the request.
	for header, values := range redactedHeaders {
		for i, value := range values {
			values[i] = m.responseHeaderValue(strings.ToLower(header), value, inputs)
		}
	}

	return redactedHeaders
}

// Check the ASCII allowlist directly so commands that never receive a
// response do not pay to compile a bounded repetition at startup.
func validRequestID(id string) bool {
	if len(id) == 0 || len(id) > 256 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '.', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

// Collect inputs once per diagnostic copy. The final request can carry
// credentials added after the initial request dump.
type headerInputs struct {
	callerID       bool
	private, other []string
}

func collectHeaderInputs(sensitive []string, original, final *http.Request) headerInputs {
	var in headerInputs
	for i, req := range []*http.Request{original, final} {
		if req == nil || i == 1 && req == original {
			continue
		}
		for name, values := range req.Header {
			if i == 0 && strings.EqualFold(name, "X-Request-ID") {
				in.callerID = true
			}
			private := isSensitiveHeader(sensitive, name)
			for _, value := range values {
				n := len(in.private)
				in.private = AppendHeaderCredentials(in.private, name, value)
				if len(in.private) != n {
					continue
				}
				if private {
					in.private = append(in.private, value)
				} else {
					in.other = append(in.other, value)
				}
			}
		}
	}
	return in
}

// SafeRequestID rejects reflected caller input in both readable errors and
// diagnostics. The final request may contain credentials added by middleware.
func SafeRequestID(id string, original, final *http.Request) string {
	if id == "" {
		return ""
	}
	return collectHeaderInputs(sensitiveHeaders, original, final).requestID(id)
}

func (in headerInputs) requestID(id string) string {
	if in.callerID || !validRequestID(id) || ReflectsValue(id, in.private) || ReflectsValue(id, in.other) {
		return ""
	}
	return id
}

const embeddedCredentialLength = 8

// ReflectsValue matches short inputs only as complete values. A cookie flag or
// short username often occurs inside an unrelated server-generated identifier.
func ReflectsValue(value string, inputs []string) bool {
	matches := func(token string) bool {
		return token != "" && (value == token || len(token) >= embeddedCredentialLength && strings.Contains(value, token))
	}
	for _, raw := range inputs {
		// Spaces can be part of decoded credentials. Also check the forms
		// that HTTP and the SDK produce when trimming header whitespace.
		wire := strings.Trim(raw, " \t")
		trimmed := strings.TrimSpace(wire)
		if matches(raw) || wire != raw && matches(wire) || trimmed != wire && matches(trimmed) {
			return true
		}
	}
	return false
}

// Short credentials can span complete segments, including the delimiting
// slashes. A separator by itself must not hide every path.
func (m *RequestLogger) reflectsCredential(value string, private []string) bool {
	matches := func(s string) bool {
		return ReflectsValue(s, private) || m.ContainsCredential != nil && m.ContainsCredential(s)
	}
	if matched := matches(value); matched || !strings.Contains(value, "/") {
		return matched
	}
	boundary := func(i int) bool {
		return i == 0 || i == len(value) || value[i-1] == '/' || value[i] == '/'
	}
	for start := 0; start < len(value); start++ {
		if !boundary(start) {
			continue
		}
		for end := start + 1; end <= len(value) && end-start < embeddedCredentialLength; end++ {
			part := value[start:end]
			if boundary(end) && strings.Trim(part, "/") != "" && matches(part) {
				return true
			}
		}
	}
	return false
}

// Header names alone do not establish that a value is safe. A gateway
// can put a signed URL or an echoed request credential in any field.
func (m *RequestLogger) responseHeaderValue(name, value string, inputs headerInputs) string {
	if value == redactedPlaceholder || len(value) > 1024 {
		return redactedPlaceholder
	}
	raw := value
	switch name {
	case "content-type":
		// Parameters can carry arbitrary text, including signed URLs.
		value = mediaType(value)
		if !strings.Contains(value, "/") {
			return redactedPlaceholder
		}
		raw, _, _ = strings.Cut(raw, ";")
		raw = strings.TrimSpace(raw)
	case "x-request-id":
		if inputs.requestID(value) == "" || m.ContainsCredential != nil && m.ContainsCredential(value) {
			return redactedPlaceholder
		}
		return value
	case "content-length":
		if _, err := strconv.ParseUint(value, 10, 64); err != nil {
			return redactedPlaceholder
		}
	case "retry-after":
		if _, err := strconv.ParseUint(value, 10, 64); err == nil {
			break
		}
		fallthrough
	case "date":
		if _, err := http.ParseTime(value); err != nil {
			return redactedPlaceholder
		}
	default:
		return redactedPlaceholder
	}
	// Compare before MIME parsing can lowercase a reflected credential.
	if m.reflectsCredential(raw, inputs.private) || raw != value && m.reflectsCredential(value, inputs.private) {
		return redactedPlaceholder
	}
	return value
}
