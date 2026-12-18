package audio

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpeechEventsRequireValidResponseBeforeCaptureOrDownload(t *testing.T) {
	parent := context.WithValue(t.Context(), speechOutputKey{}, SpeechPresentation{})
	req, err := http.NewRequestWithContext(parent, http.MethodPost, "https://example.invalid/audio/speech", nil)
	require.NoError(t, err)
	missing := req.WithContext(t.Context())
	capture := req.WithContext(context.WithValue(parent, audioCaptureKey{}, &audioCapture{}))
	for _, tc := range []struct {
		name        string
		final       *http.Request
		media, want string
	}{
		{"omitted request", nil, "audio/mpeg", "text/event-stream"},
		{"missing presentation", missing, "audio/mpeg", "text/event-stream"},
		{"active capture", capture, "audio/mpeg", "text/event-stream"},
		{"events without presentation", missing, "text/event-stream", "select an output"},
		{"events during capture", capture, "text/event-stream", "select an output"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReader("private-marker")
			res, err := expectSpeechEvents(req, func(*http.Request) (*http.Response, error) {
				return &http.Response{Request: tc.final, StatusCode: 200, Header: http.Header{"Content-Type": {tc.media}}, Body: io.NopCloser(body)}, nil
			})
			require.NoError(t, err)
			defer res.Body.Close()
			handled, message, err := WriteSpeech(res, io.Discard, "")
			require.True(t, handled)
			require.Empty(t, message)
			require.ErrorContains(t, err, tc.want)
			require.Equal(t, len("private-marker"), body.Len())
		})
	}
}
