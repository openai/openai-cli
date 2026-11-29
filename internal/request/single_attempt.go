package request

import (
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
	options := []option.RequestOption{option.WithMaxRetries(0)}
	client := http.Client{Transport: http.DefaultTransport}
	configured, _ := command.Root().Metadata[MTLSHTTPClientMetadata].(*http.Client)
	if configured != nil {
		client = *configured
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		// Keep custom transports intact, as the SDK does for wrapped defaults.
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
