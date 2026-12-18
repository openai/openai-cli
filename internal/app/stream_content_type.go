package app

import (
	"io"
	"mime"
	"net/http"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v4/option"
)

// The SDK falls back to an SSE decoder for arbitrary content types. In
// particular a JSON document can look like a successful, empty event stream.
// Fail on read, outside the transport retry loop, and leave close to the SDK.
func requireEventStream(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err == nil && res != nil && res.Body != nil && res.StatusCode >= 200 && res.StatusCode < 300 {
		media, _, parseErr := mime.ParseMediaType(res.Header.Get("Content-Type"))
		if parseErr != nil || media != "text/event-stream" || len(res.Header.Values("Content-Type")) != 1 {
			res.Body = invalidEventStream{res.Body}
		}
	}
	return res, err
}

type invalidEventStream struct{ io.Closer }

func (invalidEventStream) Read([]byte) (int, error) {
	return 0, &commands.LocalError{Message: "Expected a text/event-stream response. Check the request status before retrying. Omit --stream if the model does not support streaming."}
}
