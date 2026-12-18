package debugmiddleware

import (
	"net/http"
	"net/http/httputil"
	"reflect"
	"strings"
	"testing"
)

func TestResponseHeaderPolicy(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"X-Auth-Token", "x-client-secret", "X-Amz-Security-Token", "CF-Access-Client-Secret", "X-Gateway", "Authorization", "Proxy-Authorization", "Location"} {
		t.Run(name, func(t *testing.T) {
			headers := http.Header{name: {"synthetic-first", "synthetic-second"}}
			original := headers.Clone()
			response := &http.Response{Header: headers, Trailer: headers.Clone()}
			got := NewRequestLogger().redactResponse(response, nil)
			want := http.Header{name: {redactedPlaceholder, redactedPlaceholder}}
			if !reflect.DeepEqual(got.Header, want) || !reflect.DeepEqual(got.Trailer, want) {
				t.Errorf("redactResponse(%q) = headers %v, trailers %v; want %v", name, got.Header, got.Trailer, want)
			}
			if !reflect.DeepEqual(response.Header, original) || !reflect.DeepEqual(response.Trailer, original) {
				t.Errorf("redactResponse(%q) mutated original headers or trailers", name)
			}
		})
	}
	for name, value := range map[string]string{
		"Content-Type": "application/json", "content-length": "42", "DATE": "Tue, 15 Nov 1994 08:12:31 GMT",
		"Retry-After": "5", "x-request-id": "req_synthetic",
	} {
		t.Run(name, func(t *testing.T) {
			headers := http.Header{name: {value}}
			if got := NewRequestLogger().redactResponseHeaders(headers, headerInputs{}); !reflect.DeepEqual(got, headers) {
				t.Errorf("redactResponseHeaders(%q) = %v, want %v", name, got, headers)
			}
			want := http.Header{name: {redactedPlaceholder}}
			if got := NewRequestLogger(http.CanonicalHeaderKey(name)).redactResponseHeaders(headers, headerInputs{}); !reflect.DeepEqual(got, want) {
				t.Errorf("redactResponseHeaders(%q) with explicit sensitive name = %v, want %v", name, got, want)
			}
		})
	}
}

func TestResponseDumpOmitsPrivateLength(t *testing.T) {
	logger := NewRequestLogger("X-Private")
	req := &http.Request{Header: http.Header{"X-Private": {"42"}}}
	resp := &http.Response{ProtoMajor: 1, ProtoMinor: 1, StatusCode: 200, ContentLength: 42}
	dump, err := httputil.DumpResponse(logger.redactResponse(resp, req), false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(dump), "200 OK") || strings.Contains(string(dump), "Content-Length:") ||
		strings.Contains(string(dump), "Connection: close") {
		t.Errorf("unexpected response metadata in diagnostic copy: %q", dump)
	}
	if resp.ContentLength != 42 || resp.Uncompressed {
		t.Error("redaction changed the original response")
	}
}

func TestResponseDumpSensitiveLengthName(t *testing.T) {
	logger := NewRequestLogger("CONTENT-length")
	for _, name := range []string{"Content-Length", "content-length", "CONTENT-LENGTH", ""} {
		t.Run(name, func(t *testing.T) {
			resp := &http.Response{ProtoMajor: 1, ProtoMinor: 1, StatusCode: 200, ContentLength: 42}
			if name != "" {
				resp.Header = http.Header{name: {"42"}}
			}
			dump, err := httputil.DumpResponse(logger.redactResponse(resp, nil), false)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(dump), "200 OK") || strings.Contains(strings.ToLower(string(dump)), "content-length: 42") {
				t.Errorf("unexpected response metadata in diagnostic copy: %q", dump)
			}
			if resp.ContentLength != 42 || resp.Uncompressed || name != "" && resp.Header[name][0] != "42" {
				t.Error("redaction changed the original response")
			}
		})
	}
}

func TestPrivateHeaderWhitespace(t *testing.T) {
	logger := NewRequestLogger("X-Private")
	for _, tc := range []struct{ name, value string }{
		{"X-Private", " \t\u00a0key\t"},
		{"X-Api-Key", "\u00a0key"},
		{"Authorization", "Bearer \u00a0key"},
		{"Proxy-Authorization", "Bearer\t\u00a0key"},
	} {
		req := &http.Request{Header: http.Header{tc.name: {tc.value}}}
		inputs := collectHeaderInputs(logger.sensitiveHeaders, req, nil)
		if !logger.reflectsCredential("/v1/\u00a0key", inputs.private) ||
			!logger.reflectsCredential("/v1/key", inputs.private) || logger.reflectsCredential("/v1/monkey", inputs.private) {
			t.Errorf("unexpected path redaction for %s", tc.name)
		}
	}
}

func TestShortPathCredentialBoundaries(t *testing.T) {
	logger := NewRequestLogger()
	for _, tc := range []struct {
		private string
		match   bool
	}{
		{"/", false}, {"a/b", true}, {"/a/b/", true},
		{"a/b/c", false}, {"b/ca", false}, {"at/", false},
	} {
		if logger.reflectsCredential("/v1/a/b/cat/models", []string{tc.private}) != tc.match {
			t.Errorf("unexpected path match for %q", tc.private)
		}
	}
}

func TestResponseShortCredentialBoundaries(t *testing.T) {
	logger := NewRequestLogger()
	inputs := headerInputs{private: []string{"a", "1", "Test"}}
	for _, tc := range []struct{ name, value, want string }{
		{"content-type", "application/json", "application/json"},
		{"content-type", "application/Test; charset=utf-8", redactedPlaceholder},
		{"content-length", "12", "12"},
		{"retry-after", "1", redactedPlaceholder},
		{"x-request-id", "req_abc1-Test", "req_abc1-Test"},
		{"x-request-id", "Test", redactedPlaceholder},
	} {
		if got := logger.responseHeaderValue(tc.name, tc.value, inputs); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestResponseOperationalValues(t *testing.T) {
	logger := NewRequestLogger()
	logger.ContainsCredential = func(value string) bool { return value == "synthetic-secret" }
	for _, tc := range []struct{ name, value, want string }{
		{"content-type", `text/event-stream; private="https://example.invalid/?sig=private"`, "text/event-stream"},
		{"content-type", "invalid", redactedPlaceholder},
		{"x-request-id", "signed?sig=value", redactedPlaceholder},
		{"x-request-id", "synthetic-secret", redactedPlaceholder},
		{"content-length", "Tue, 15 Nov 1994 08:12:31 GMT", redactedPlaceholder},
		{"retry-after", "Tue, 15 Nov 1994 08:12:31 GMT", "Tue, 15 Nov 1994 08:12:31 GMT"},
		{"date", "123", redactedPlaceholder},
	} {
		if got := logger.responseHeaderValue(tc.name, tc.value, headerInputs{}); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestSafeRequestIDAlphabetAndLength(t *testing.T) {
	for b := 0; b < 256; b++ {
		id := "req-" + string([]byte{byte(b)})
		want := ""
		if strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-", rune(b)) {
			want = id
		}
		if got := SafeRequestID(id, nil, nil); got != want {
			t.Errorf("byte %02x: got %q, want %q", b, got, want)
		}
	}
	for _, id := range []string{"A", strings.Repeat("x", 256)} {
		if got := SafeRequestID(id, nil, nil); got != id {
			t.Errorf("rejected valid ID of length %d", len(id))
		}
	}
	for _, id := range []string{"", "réq", strings.Repeat("x", 257)} {
		if got := SafeRequestID(id, nil, nil); got != "" {
			t.Errorf("accepted invalid ID %q", got)
		}
	}
}

func TestSafeRequestIDRejectsReflectedHeaders(t *testing.T) {
	const id = "req-fixture-marker"
	caller := &http.Request{Header: http.Header{"X-Request-Id": {"unrelated"}}}
	final := &http.Request{Header: http.Header{"Authorization": {"Bearer fixture-marker"}}}
	if SafeRequestID(id, caller, nil) != "" || SafeRequestID(id, nil, final) != "" {
		t.Fatal("expected caller-provided and reflected request IDs to be suppressed")
	}
}
