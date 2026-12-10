package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type statusTestTransport func(*http.Request) (*http.Response, error)

func (f statusTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

const emptyStatusFixture = `{"page_title":"OpenAI","page_url":"https://status.openai.com/","ongoing_incidents":[],"in_progress_maintenances":[],"scheduled_maintenances":[],"notices":[]}`

func TestProbePublicStatusResponses(t *testing.T) {
	events := strings.Replace(emptyStatusFixture, `"ongoing_incidents":[]`, `"ongoing_incidents":[{},{}]`, 1)
	tests := []struct {
		name, body, status, reason string
		code, incidents            int
	}{
		{"empty", emptyStatusFixture, "ok", "no_events", 200, 0},
		{"events", events, "warning", "events_reported", 200, 2},
		{"login page", "<html>EXPOSE</html>", "error", "invalid_response", 200, -1},
		{"malformed", `{"page_title":`, "error", "invalid_response", 200, -1},
		{"wrong page", strings.Replace(emptyStatusFixture, `"OpenAI"`, `"Other"`, 1), "error", "invalid_response", 200, -1},
		{"missing array", strings.Replace(emptyStatusFixture, `,"notices":[]`, "", 1), "error", "invalid_response", 200, -1},
		{"null array", strings.Replace(emptyStatusFixture, `"notices":[]`, `"notices":null`, 1), "error", "invalid_response", 200, -1},
		{"invalid item", strings.Replace(emptyStatusFixture, `"notices":[]`, `"notices":[null]`, 1), "error", "invalid_response", 200, -1},
		{"duplicate key", strings.Replace(emptyStatusFixture, `"notices":[]`, `"notices":[],"notices":[]`, 1), "error", "invalid_response", 200, -1},
		{"server error", "EXPOSE", "error", "unavailable", 503, -1},
		{"oversize", strings.Repeat("x", doctorInspectionBytes+1), "error", "invalid_response", 200, -1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: statusTestTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.String() != doctorStatusURL || len(req.Header) != 0 || req.Body != nil {
					t.Errorf("unexpected request: %s %s headers=%v", req.Method, req.URL, req.Header)
				}
				if _, ok := req.Context().Deadline(); !ok {
					t.Error("request has no deadline")
				}
				return &http.Response{StatusCode: tc.code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body)), Request: req}, nil
			})}
			got, err := probePublicStatus(context.Background(), client, doctorStatusURL)
			if err != nil {
				t.Fatal(err)
			}
			if calls != 1 || got.Status != tc.status || string(got.Reason) != tc.reason || got.HTTPStatus != tc.code {
				t.Fatalf("calls=%d result=%+v", calls, got)
			}
			if strings.Contains(got.Detail, "EXPOSE") {
				t.Fatalf("response body leaked: %q", got.Detail)
			}
			if tc.incidents >= 0 {
				if got.StatusSummary == nil || got.StatusSummary.OngoingIncidents != tc.incidents {
					t.Fatalf("unexpected summary: %+v", got.StatusSummary)
				}
				if !strings.Contains(got.Detail, "account or workload") {
					t.Fatalf("missing scope limitation: %q", got.Detail)
				}
			} else if got.StatusSummary != nil {
				t.Fatalf("invalid response produced summary: %+v", got.StatusSummary)
			}
		})
	}
}

func TestProbePublicStatusTransportAndCancellation(t *testing.T) {
	client := &http.Client{Transport: statusTestTransport(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("EXPOSE")
	})}
	got, err := probePublicStatus(context.Background(), client, doctorStatusURL)
	if err != nil || got.Status != "error" || string(got.Reason) != "unavailable" || strings.Contains(got.Detail, "EXPOSE") {
		t.Fatalf("transport failure: result=%+v err=%v", got, err)
	}
	blocked := &http.Client{Transport: statusTestTransport(func(req *http.Request) (*http.Response, error) {
		<-req.Context().Done()
		return nil, req.Context().Err()
	})}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = probePublicStatus(ctx, blocked, doctorStatusURL)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestDoctorStatusDoesNotFollowRedirect(t *testing.T) {
	calls := 0
	client := newDoctorStatusClient()
	client.Transport = statusTestTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{
			StatusCode: http.StatusFound,
			Header:     http.Header{"Location": []string{"https://other.example/"}},
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})
	check, err := probePublicStatus(context.Background(), client, doctorStatusURL)
	if err != nil || calls != 1 || check.Status != "error" || check.HTTPStatus != http.StatusFound {
		t.Fatalf("redirect: calls=%d check=%+v err=%v", calls, check, err)
	}
}
