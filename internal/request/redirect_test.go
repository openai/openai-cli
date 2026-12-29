package request

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	mtlstest "github.com/openai/openai-cli/internal/testutil/mtls"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestRequestRedirectOrigins(t *testing.T) {
	pki := mtlstest.NewPKI(t)
	cert, key := mtlstest.WriteClientFiles(t, pki.ClientChainPEM, pki.ClientKeyPEM)
	const base = "https://σ.example.test"
	t.Setenv("OPENAI_BASE_URL", base)
	t.Setenv("OPENAI_API_KEY", "fixture")
	t.Setenv("OPENAI_ADMIN_KEY", "")
	t.Setenv("OPENAI_CUSTOM_HEADERS", "")
	for _, tt := range []struct {
		name, target string
		status       int
		allow        bool
	}{
		{"same host", "σ.EXAMPLE.test:443", 307, true},
		{"different HTTP authority", "Σ.example.test", 307, false},
		{"relative", "", 308, true},
		{"different host", "other.example.test", 302, false},
		{"different DNS name", "ς.example.test", 307, false},
		{"permanent redirect", "ς.example.test", 308, false},
		{"different port", "σ.example.test:444", 308, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls, certs atomic.Int32
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if len(r.TLS.PeerCertificates) > 0 {
					certs.Add(1)
				}
				if r.URL.Path != "/next" {
					target := "/next"
					if tt.target != "" {
						target = "https://" + tt.target + target
					}
					w.Header().Set("Location", target+"?id=private-fixture")
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("X-Should-Retry", "true")
					w.Header().Set("Retry-After-Ms", "1")
					w.WriteHeader(tt.status)
					_, _ = io.WriteString(w, "{}")
					return
				}
				if !strings.EqualFold(strings.TrimSuffix(r.Host, ":443"), "xn--4xa.example.test") {
					t.Errorf("unexpected redirect Host: %q", r.Host)
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || strings.TrimSpace(string(body)) != `{"input":"fixture"}` {
					t.Errorf("redirect body = %q, error = %v", body, err)
				}
				if r.Method != http.MethodPost || r.Header.Get("X-Fixture") != "marker" {
					t.Error("redirect lost POST or fixture header")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, "{}")
			}))
			srv.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
			srv.StartTLS()
			defer srv.Close()
			transport := srv.Client().Transport.(*http.Transport).Clone()
			transport.TLSClientConfig.ServerName = "example.com"
			var dials atomic.Int32
			transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
				dials.Add(1)
				return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
			}
			prev := http.DefaultTransport
			http.DefaultTransport = transport
			defer func() { http.DefaultTransport = prev }()
			for _, mode := range []string{"default", "single", "credential", "mtls", "mtls single", "confirmed", "mtls confirmed"} {
				t.Run(mode, func(t *testing.T) {
					calls.Store(0)
					certs.Store(0)
					dials.Store(0)
					cmd := &cli.Command{Name: "openai"}
					mtls := strings.HasPrefix(mode, "mtls")
					confirmed := strings.HasSuffix(mode, "confirmed")
					if mtls {
						client, err := NewMTLSHTTPClient(cert, key, base)
						require.NoError(t, err)
						cmd.Metadata = map[string]any{MTLSHTTPClientMetadata: client}
					}
					opts := DefaultOptions(cmd, "test")
					switch mode {
					case "single", "mtls single":
						opts = append(opts, SingleAttemptOptions(cmd)...)
					case "credential":
						opts = append(opts, CredentialWriteOptions(cmd)...)
					case "confirmed", "mtls confirmed":
						opts = append(opts, ConfirmedMutationOptions(cmd, false)...)
					}
					client := openai.NewClient(opts...)
					var res []byte
					err := client.Post(t.Context(), "start", map[string]string{"input": "fixture"}, &res, option.WithHeader("X-Fixture", "marker"))
					if tt.allow && !confirmed {
						require.NoError(t, err)
						require.EqualValues(t, 2, calls.Load())
					} else {
						require.EqualValues(t, 1, dials.Load())
						require.EqualValues(t, 1, calls.Load())
						var failure *url.Error
						require.ErrorAs(t, err, &failure)
						require.Equal(t, "Post", failure.Op)
						require.Empty(t, failure.URL)
						require.NotContains(t, err.Error(), "private-fixture")
						if !confirmed {
							require.ErrorIs(t, err, errRedirectOrigin)
						}
					}
					if mtls {
						require.Equal(t, calls.Load(), certs.Load())
					} else {
						require.Zero(t, certs.Load())
					}
				})
			}
		})
	}
}
