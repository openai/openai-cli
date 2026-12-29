package request

import (
	"io"
	"net"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
	"golang.org/x/net/idna"
)

// SingleAttemptOptions keeps the SDK and the HTTP transport from replaying
// writes after a lost response. A recognized idempotency header
// can make net/http replay a write on a reused connection even with no SDK retry.
func SingleAttemptOptions(command *cli.Command) []option.RequestOption {
	return singleAttemptOptions(command, false)
}

// CredentialWriteOptions also preserves the status of incomplete credential responses.
func CredentialWriteOptions(command *cli.Command) []option.RequestOption {
	return append(SingleAttemptOptions(command), option.WithMiddleware(markCredentialWriteResponseRead))
}

// ConfirmedMutationOptions restricts a terminal approval to one request at the reviewed target.
func ConfirmedMutationOptions(command *cli.Command, credentialWrite bool) []option.RequestOption {
	options := singleAttemptOptions(command, true)
	if credentialWrite {
		options = append(options, option.WithMiddleware(markCredentialWriteResponseRead))
	}
	return options
}

// CloseLoopbackConnection keeps reads and writes out of the Go SDK's shared
// HTTP loopback pool. On a reused connection net/http can replay a write with
// an idempotency header, even with SDK retries disabled. Apply this middleware
// before the command's first request, including any reads before a mutation.
func CloseLoopbackConnection(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	if req.URL.Scheme == "http" {
		req.Close = true
	}
	return next(req)
}

func singleAttemptOptions(command *cli.Command, confirmed bool) []option.RequestOption {
	options := []option.RequestOption{option.WithMaxRetries(0)}
	client := http.Client{Transport: http.DefaultTransport}
	configured, _ := command.Root().Metadata[MTLSHTTPClientMetadata].(*http.Client)
	if configured != nil {
		client = *configured
	}
	loopback := configured == nil && usesLoopbackHTTP(command)
	if loopback {
		// The SDK bypasses custom transports for authenticated loopback HTTP.
		options = append(options, option.WithMiddleware(CloseLoopbackConnection))
	}
	if confirmed {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return redirectError("the confirmed action returned a redirect; check the API address before trying again")
		}
	} else if configured == nil {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if err := checkRequestRedirect(req, via); err != nil {
				return err
			}
			// net/http creates a new request for each redirect.
			if loopback {
				req.Close = true
			}
			return nil
		}
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		// Keep custom transports intact, as the SDK does for wrapped defaults.
		if confirmed || configured == nil {
			return append(options, option.WithHTTPClient(&client))
		}
		return options
	}
	transport = transport.Clone()
	if configured == nil {
		transport.ResponseHeaderTimeout = openAISDKResponseHeaderTimeout
	}
	transport.DisableKeepAlives = true
	client.Transport = nonReplayableTransport{Transport: transport, confirmed: confirmed}
	return append(options, option.WithHTTPClient(&client))
}

// CredentialWriteResponseReadError marks an incomplete response after headers arrived.
type CredentialWriteResponseReadError struct {
	StatusCode int
	cause      error
}

func (e *CredentialWriteResponseReadError) Error() string { return e.cause.Error() }
func (e *CredentialWriteResponseReadError) Unwrap() error { return e.cause }

type credentialWriteResponseBody struct {
	io.ReadCloser
	statusCode int
}

func (body credentialWriteResponseBody) Read(buffer []byte) (int, error) {
	n, err := body.ReadCloser.Read(buffer)
	if err != nil && err != io.EOF {
		err = &CredentialWriteResponseReadError{StatusCode: body.statusCode, cause: err}
	}
	return n, err
}

func markCredentialWriteResponseRead(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	response, err := next(request)
	if err == nil && response != nil && response.Body != nil && response.Body != http.NoBody {
		response.Body = credentialWriteResponseBody{ReadCloser: response.Body, statusCode: response.StatusCode}
	}
	return response, err
}

type nonReplayableTransport struct {
	*http.Transport
	confirmed bool
}

func (transport nonReplayableTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if transport.confirmed && request.Method == http.MethodPost && (request.Body == nil || request.Body == http.NoBody) {
		return roundTripOnSingleConnection(transport.Transport, request)
	}
	// Leave GetBody on the original request for the HTTP client's redirect policy.
	return WithoutBodyReplay(request, transport.Transport.RoundTrip)
}

// WithoutBodyReplay prevents net/http from rewinding a write's body after a failed attempt.
func WithoutBodyReplay(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	attempt := *request
	attempt.GetBody = nil
	// HTTP/2 can replay bodyless requests without a rewind function.
	// An empty, non-rewindable body keeps DELETE empty on the wire.
	if attempt.Method == http.MethodDelete && (attempt.Body == nil || attempt.Body == http.NoBody) {
		attempt.Body = io.NopCloser(strings.NewReader(""))
	}
	return next(&attempt)
}

// A single ClientConn has no transport retry loop. Keeping the POST body as-is
// also preserves Content-Length: 0 on servers that negotiate HTTP/1.1.
func roundTripOnSingleConnection(transport *http.Transport, req *http.Request) (*http.Response, error) {
	if transport.Proxy != nil {
		// NewClientConn only knows the address. Select the proxy with the actual request.
		proxy, err := transport.Proxy(req)
		if err != nil {
			return nil, err
		}
		transport = transport.Clone()
		transport.Proxy = http.ProxyURL(proxy)
	}
	host := req.URL.Hostname()
	if strings.IndexFunc(host, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0 {
		if ascii, err := idna.Lookup.ToASCII(host); err == nil {
			host = ascii
		}
	}
	address := net.JoinHostPort(host, req.URL.Port())
	conn, err := transport.NewClientConn(req.Context(), req.URL.Scheme, address)
	if err != nil {
		return nil, err
	}
	res, err := conn.RoundTrip(req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if res.Body == http.NoBody {
		conn.Close()
	} else {
		res.Body = singleConnResponseBody{res.Body, conn}
	}
	return res, nil
}

type singleConnResponseBody struct {
	io.ReadCloser
	conn *http.ClientConn
}

func (body singleConnResponseBody) Close() error {
	defer body.conn.Close()
	return body.ReadCloser.Close()
}
