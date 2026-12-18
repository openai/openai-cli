package app

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/stretchr/testify/require"
)

type streamProbeBody struct {
	io.Reader
	closed int
}

func (b *streamProbeBody) Close() error {
	b.closed++
	return nil
}

func TestRequireEventStream(t *testing.T) {
	for _, media := range [][]string{nil, {"application/json"}, {"text/event-stream", "text/html"}} {
		reader := strings.NewReader("private-marker")
		body := &streamProbeBody{Reader: reader}
		res, err := requireEventStream(nil, func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: http.StatusOK, Body: body, Header: http.Header{"Content-Type": media}}, nil
		})
		// An error returned directly to the SDK here could replay a POST.
		require.NoError(t, err)
		decoder := ssestream.NewDecoder(res)
		require.False(t, decoder.Next())
		require.ErrorContains(t, decoder.Err(), "text/event-stream")
		require.Equal(t, len("private-marker"), reader.Len())
		require.NoError(t, decoder.Close())
		require.Equal(t, 1, body.closed)
	}
}

func TestRequireEventStreamPreservesTransportResults(t *testing.T) {
	for _, status := range []int{http.StatusSwitchingProtocols, http.StatusTemporaryRedirect, http.StatusBadRequest, http.StatusInternalServerError} {
		body := io.NopCloser(strings.NewReader(""))
		res, err := requireEventStream(nil, func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: body}, nil
		})
		require.NoError(t, err)
		require.Equal(t, body, res.Body)
	}
	failure := errors.New("transport failure")
	res, err := requireEventStream(nil, func(*http.Request) (*http.Response, error) {
		return nil, failure
	})
	require.Nil(t, res)
	require.ErrorIs(t, err, failure)
}
