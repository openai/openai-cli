package request

import (
	"context"
	"net/http"
	"net/url"

	"github.com/urfave/cli/v3"
)

// ProxyError distinguishes a failed proxy negotiation from an API response.
// The proxy can supply arbitrary status text and authentication challenges.
type ProxyError struct {
	Status int
	cause  error
}

func (e *ProxyError) Error() string { return "proxy configuration or CONNECT failed" }
func (e *ProxyError) Unwrap() error { return e.cause }

// DiagnosticClient keeps the CLI's proxy and mTLS policy, but never follows
// redirects. The SDK still enforces credential isolation and direct loopback.
func DiagnosticClient(root *cli.Command) *http.Client {
	client := http.Client{Transport: http.DefaultTransport}
	if configured, _ := root.Metadata[MTLSHTTPClientMetadata].(*http.Client); configured != nil {
		client = *configured
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if base, ok := client.Transport.(*http.Transport); ok {
		transport := base.Clone()

		if proxy := transport.Proxy; proxy != nil {
			transport.Proxy = func(req *http.Request) (*url.URL, error) {
				endpoint, err := proxy(req)
				if err != nil {
					return nil, &ProxyError{cause: err}
				}
				return endpoint, nil
			}
		}
		previous := transport.OnProxyConnectResponse
		transport.OnProxyConnectResponse = func(ctx context.Context, proxy *url.URL, req *http.Request, res *http.Response) error {
			if previous != nil {
				if err := previous(ctx, proxy, req, res); err != nil {
					return &ProxyError{Status: res.StatusCode, cause: err}
				}
			}
			if res.StatusCode != http.StatusOK {
				return &ProxyError{Status: res.StatusCode}
			}
			return nil
		}
		client.Transport = diagnosticTransport{transport}
	}
	return &client
}

// Even with zero SDK retries, HTTP/2 may replay a bodyless GET on a
// different connection. Use the same single connection as confirmed writes.
type diagnosticTransport struct{ *http.Transport }

func (t diagnosticTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return roundTripOnSingleConnection(t.Transport, req)
}
