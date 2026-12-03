package request

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/stretchr/testify/require"
)

type unreadRetryBody struct {
	t      *testing.T
	closed bool
}

func (body *unreadRetryBody) Read([]byte) (int, error) {
	body.t.Fatal("read a retry response before the SDK made its final attempt")
	return 0, io.EOF
}

func (body *unreadRetryBody) Close() error {
	body.closed = true
	return nil
}

func TestGatewayErrorEnvelopePreservesRetryAndSuccess(t *testing.T) {
	retried := &unreadRetryBody{t: t}
	attempts := 0
	transport := defaultOptionsTransport(func(req *http.Request) (*http.Response, error) {
		attempts++
		res := &http.Response{Header: make(http.Header), Request: req}
		if attempts == 1 {
			res.StatusCode, res.Body = http.StatusServiceUnavailable, retried
			res.Header.Set("retry-after-ms", "1")
		} else {
			res.StatusCode, res.Body = http.StatusOK, io.NopCloser(strings.NewReader(`{"id":"fixture","object":"model"}`))
			res.Header.Set("Content-Type", "application/json")
		}
		return res, nil
	})
	client := openai.NewClient(option.WithBaseURL("https://example.invalid/v1"), option.WithAPIKey("synthetic"),
		option.WithHTTPClient(&http.Client{Transport: transport}), option.WithMaxRetries(1), option.WithMiddleware(GatewayErrorEnvelope))
	model, err := client.Models.Get(t.Context(), "fixture")
	require.NoError(t, err)
	require.Equal(t, "fixture", model.ID)
	require.Equal(t, 2, attempts)
	require.True(t, retried.closed)
}
