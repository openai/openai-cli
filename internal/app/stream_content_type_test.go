package app

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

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

func TestEventStreamLineEndings(t *testing.T) {
	const wire = "\ufeff: hello\r\nevent: first\rdata: one\rdata: two\r\r\ndata: three\n\r"
	for split := 0; split <= len(wire); split++ {
		source := io.MultiReader(strings.NewReader(wire[:split]), strings.NewReader(wire[split:]))
		body := &streamProbeBody{Reader: source}
		res, err := requireEventStream(nil, func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}, nil
		})
		require.NoError(t, err)
		decoder := ssestream.NewDecoder(res)
		require.True(t, decoder.Next(), split)
		require.Equal(t, "first", decoder.Event().Type)
		require.Equal(t, "one\ntwo\n", string(decoder.Event().Data))
		require.True(t, decoder.Next())
		require.Equal(t, "three\n", string(decoder.Event().Data))
		require.False(t, decoder.Next())
		require.NoError(t, decoder.Err())
		require.NoError(t, decoder.Close())
		require.Equal(t, 1, body.closed)
	}
}

func TestEventStreamLinesPreserveReadErrors(t *testing.T) {
	failure := errors.New("transport failed")
	source := io.MultiReader(iotest.OneByteReader(strings.NewReader("one\r\ntwo\r\r")), iotest.ErrReader(failure))
	got, err := io.ReadAll(&eventStreamLines{ReadCloser: io.NopCloser(source)})
	require.ErrorIs(t, err, failure)
	require.Equal(t, "one\ntwo\n\n", string(got))
}

func TestEventStreamLinesDeliverBeforeNextRead(t *testing.T) {
	const frame = "data: one\r\r"
	next := strings.NewReader("data: two\r\r")
	body := &eventStreamLines{ReadCloser: io.NopCloser(io.MultiReader(strings.NewReader(frame), next))}
	defer body.Close()
	buffer := make([]byte, 64)
	n, err := body.Read(buffer)
	require.NoError(t, err)
	require.Equal(t, "data: one\n\n", string(buffer[:n]))
	require.Equal(t, len(frame), next.Len())
}
