package auth

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestDoctorOnlineCancellation(t *testing.T) {
	for _, stage := range []string{"headers", "body"} {
		t.Run(stage, func(t *testing.T) {
			doctorTestEnv(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started, closed := make(chan struct{}), make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if stage == "body" {
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
				}
				close(started)
				select {
				case <-r.Context().Done():
					close(closed)
				case <-time.After(3 * time.Second):
					t.Error("probe left connection open")
				}
			}))
			defer server.Close()
			t.Setenv("OPENAI_BASE_URL", server.URL)
			t.Setenv("OPENAI_API_KEY", "synthetic-private")
			var out bytes.Buffer
			root := authStatusTestRoot(&out)
			RegisterDoctor(root, doctorTestOptions)
			done := make(chan error, 1)
			go func() { done <- root.Run(ctx, []string{"openai", "doctor", "--online", "--format=json"}) }()
			select {
			case <-started:
				cancel()
			case err := <-done:
				t.Fatalf("doctor returned before the request: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("no request")
			}
			select {
			case err := <-done:
				require.ErrorIs(t, err, context.Canceled)
				require.Empty(t, out.String())
			case <-time.After(2 * time.Second):
				t.Fatal("doctor did not cancel the request")
			}
			select {
			case <-closed:
			case <-time.After(2 * time.Second):
				t.Fatal("server did not observe cancellation")
			}
		})
	}
}

func TestDoctorTransportGuidance(t *testing.T) {
	for _, tc := range []struct {
		err    error
		reason doctorReason
		hint   string
	}{
		{&net.DNSError{Name: "synthetic-private"}, "dns", "DNS"},
		{&net.OpError{Op: "proxyconnect", Err: &net.DNSError{Name: "synthetic-private"}}, "proxy", "HTTPS_PROXY"},
		{context.DeadlineExceeded, "timeout", "five seconds"},
	} {
		check := doctorTransportResult(tc.err)
		require.Equal(t, tc.reason, check.Reason)
		require.Contains(t, check.Detail, tc.hint)
		require.NotContains(t, check.Detail, "synthetic-private")
	}
}
