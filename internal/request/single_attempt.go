package request

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/openai/openai-go/v3/option"
	"github.com/urfave/cli/v3"
)

// SingleAttemptOptions keeps the SDK and the HTTP transport from replaying
// credential writes after a lost response. A recognized idempotency header
// can make net/http replay a write on a reused connection even with no SDK retry.
func SingleAttemptOptions(command *cli.Command) []option.RequestOption {
	return append(singleAttemptOptions(command, false), option.WithMiddleware(markCredentialWriteResponseRead))
}

// ConfirmedMutationOptions restricts a terminal approval to one request at the reviewed target.
func ConfirmedMutationOptions(command *cli.Command, credentialWrite bool) []option.RequestOption {
	options := singleAttemptOptions(command, true)
	if credentialWrite {
		options = append(options, option.WithMiddleware(markCredentialWriteResponseRead))
	}
	return options
}

func singleAttemptOptions(command *cli.Command, confirmed bool) []option.RequestOption {
	options := []option.RequestOption{option.WithMaxRetries(0)}
	client := http.Client{Transport: http.DefaultTransport}
	configured, _ := command.Root().Metadata[MTLSHTTPClientMetadata].(*http.Client)
	if configured != nil {
		client = *configured
	}
	if confirmed {
		client.CheckRedirect = func(*http.Request, []*http.Request) error {
			return errors.New("the confirmed action returned a redirect; check the API address before trying again")
		}
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		// Keep custom transports intact, as the SDK does for wrapped defaults.
		if confirmed {
			return append(options, option.WithHTTPClient(&client))
		}
		return options
	}
	transport = transport.Clone()
	if configured == nil {
		transport.ResponseHeaderTimeout = openAISDKResponseHeaderTimeout
	}
	transport.DisableKeepAlives = true
	client.Transport = nonReplayableTransport{transport}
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
}

func (transport nonReplayableTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	// Keep GetBody on the original request for the client's redirect policy.
	// The transport itself must not rewind a credential body after a failure.
	attempt := *request
	attempt.GetBody = nil
	// HTTP/2 can replay bodyless requests without a rewind function.
	// An empty, non-rewindable body keeps DELETE empty on the wire.
	if attempt.Method == http.MethodDelete && (attempt.Body == nil || attempt.Body == http.NoBody) {
		attempt.Body = io.NopCloser(strings.NewReader(""))
	}
	return transport.Transport.RoundTrip(&attempt)
}
