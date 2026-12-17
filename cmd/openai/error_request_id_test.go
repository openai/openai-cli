package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const requestIDErrorBody = `{"error":{"message":"synthetic response detail","type":"server_error","future_field":"kept"}}`

func runRequestIDError(t *testing.T, requestID string, reflectRequestID bool, flags ...string) mainDispatchResult {
	t.Helper()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-should-retry", "false")
		w.Header().Set("X-Private-Diagnostic", "synthetic-private-other-header")
		returnedID := requestID
		if reflectRequestID {
			returnedID = r.Header.Get("X-Request-ID")
			if returnedID != "synthetic-private-reflected" {
				t.Error("custom request ID did not reach the API fixture")
			}
		}
		if returnedID != "" {
			w.Header().Set("X-Request-ID", returnedID)
		}
		w.WriteHeader(http.StatusInternalServerError)
		if _, err := io.WriteString(w, requestIDErrorBody); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(server.Close)
	args := append([]string{"openai"}, flags...)
	args = append(args, "models", "retrieve", "model_synthetic")
	got := runMainDispatchWithEnv(t, "bash", []string{
		"OPENAI_BASE_URL=" + server.URL,
		"OPENAI_API_KEY=synthetic-private-request-id-key",
		"OPENAI_ADMIN_KEY=synthetic-private-admin",
		"OPENAI_WEBHOOK_SECRET=synthetic-private-webhook",
	}, args...)
	if got.code != 1 || got.stdout != "" || requests.Load() != 1 {
		t.Fatalf("request-ID presentation changed status, data, or requests: %+v; requests=%d", got, requests.Load())
	}
	return got
}

func TestMainDispatchOutputAPIErrorRequestID(t *testing.T) {
	const requestID = "req_abc123"
	for _, tc := range []struct {
		name, responseID string
		flags            []string
		wantID           bool
		reflectID        bool
	}{
		{"ordinary", requestID, nil, true, false},
		{"quiet", requestID, []string{"--quiet"}, true, false},
		{"missing", "", nil, false, false},
		{"invalid", "https://synthetic.invalid/?token=synthetic-private-header", nil, false, false},
		{"oversized", strings.Repeat("a", 257), nil, false, false},
		{"API key reflection", "synthetic-private-request-id-key", nil, false, false},
		{"overridden key", "synthetic-private-request-id-key", []string{"--api-key", "other-test-key"}, false, false},
		{"admin key", "req_synthetic-private-admin", nil, false, false},
		{"webhook secret", "synthetic-private-webhook", nil, false, false},
		{"recognized key", "sk-proj-" + strings.Repeat("x", 34), nil, false, false},
		{"short key exact match", "test", []string{"--api-key", "test"}, false, false},
		{"short key in ordinary ID", "req_abc1-test", []string{"--api-key", "test"}, true, false},
		{"cookie flag in ordinary ID", "req_abc1-test", []string{"--header", "Cookie: enabled=1"}, true, false},
		{"username in ordinary ID", "req_abc1-test", []string{"--header",
			"Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("a:synthetic-long-password"))}, true, false},
		{"other header reflection", "synthetic-private-reflected", []string{"--header", "X-Private: synthetic-private-reflected"}, false, false},
		{"overridden header", "synthetic-private-reflected", []string{"--header", "X-Private: synthetic-private-reflected",
			"--header", "X-Private: replacement"}, false, false},
		{"quoted cookie reflection", "synthetic-private-cookie", []string{"--header", `Cookie: sid="synthetic-private-cookie"`}, false, false},
		{"decoded password reflection", "synthetic-private-password", []string{"--header",
			"Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("test:synthetic-private-password"))}, false, false},
		{"custom header reflection", "synthetic-private-reflected", []string{"--header", "X-Request-ID: synthetic-private-reflected"}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runRequestIDError(t, tc.responseID, tc.reflectID, tc.flags...)
			details := "\n\nHTTP 500: Internal Server Error.\n"
			if tc.wantID {
				details += "Request ID: " + tc.responseID + "\n"
			}
			if !strings.HasPrefix(got.stderr, "The API is temporarily unavailable.") || !strings.Contains(got.stderr, details) || strings.Contains(got.stderr, "Request ID:") != tc.wantID {
				t.Fatalf("request ID is missing, misplaced, or should be omitted: %q", got.stderr)
			}
			for _, private := range []string{"synthetic-private-", "synthetic response detail", "https://", "\x1b"} {
				if strings.Contains(got.stderr, private) {
					t.Fatalf("human error exposed unrelated or unsafe data: %q", got.stderr)
				}
			}
			if strings.Contains(got.stderr, "The API may have received the request.") ||
				strings.Contains(got.stderr, "Try fetching the data again in a moment.") ||
				!strings.Contains(got.stderr, "The API asked this client to stop retrying.") {
				t.Fatalf("request-ID display lost recovery guidance: %q", got.stderr)
			}
		})
	}
}

func TestMainDispatchOutputRequestIDMatchesDebugPolicy(t *testing.T) {
	for _, id := range []string{"req_abc1-test", "synthetic-private-request-id-key", "synthetic-private-admin", "test"} {
		t.Run(id, func(t *testing.T) {
			got := runRequestIDError(t, id, false, "--debug", "--api-key", "test", "--header", "Cookie: enabled=1")
			if id == "req_abc1-test" {
				if !strings.Contains(got.stderr, "X-Request-Id: "+id) || !strings.Contains(got.stderr, "Request ID: "+id) {
					t.Error("ordinary request ID missing from diagnostics or readable error")
				}
			} else if !strings.Contains(got.stderr, "X-Request-Id: <REDACTED>") || strings.Contains(got.stderr, "Request ID:") {
				t.Error("diagnostics and readable errors must both suppress a reflected credential")
			}
		})
	}
}

func TestMainDispatchOutputRequestIDKeepsMachineErrors(t *testing.T) {
	for _, flags := range [][]string{
		{"--format-error", "json"}, {"--format-error", "jsonl"},
		{"--format-error", "yaml"}, {"--format-error", "raw"},
		{"--format-error", "pretty"}, {"--format-error", "explore"},
		{"--format-error", "json", "--transform-error", "future_field"},
		{"--format-error", "text", "--transform-error", "future_field"},
	} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			withoutID := runRequestIDError(t, "", false, flags...)
			withID := runRequestIDError(t, "req_abc123", false, flags...)
			if withID != withoutID || strings.Contains(withID.stderr, "req_abc123") {
				t.Fatalf("request-ID metadata changed machine or extracted error bytes: without=%+v with=%+v", withoutID, withID)
			}
		})
	}
}
