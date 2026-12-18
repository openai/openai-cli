package app

import (
	"bytes"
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
		} else {
			res.Body = &eventStreamLines{ReadCloser: res.Body}
		}
	}
	return res, err
}

type invalidEventStream struct{ io.Closer }

func (invalidEventStream) Read([]byte) (int, error) {
	return 0, &commands.LocalError{Message: "Expected a text/event-stream response. Check the request status before retrying. Omit --stream if the model does not support streaming."}
}

// The SDK's line scanner recognizes LF and CRLF. SSE additionally allows
// a bare CR. Emit the line at CR immediately, even if the server is waiting
// for the client before sending another byte. Suppress only a following LF.
type eventStreamLines struct {
	io.ReadCloser
	afterCR bool
}

func (r *eventStreamLines) Read(p []byte) (int, error) {
	for {
		n, err := r.ReadCloser.Read(p)
		if n == 0 {
			return n, err
		}
		start := 0
		if !r.afterCR {
			start = bytes.IndexByte(p[:n], '\r')
			if start < 0 {
				return n, err
			}
		}
		written := start
		for _, b := range p[start:n] {
			if r.afterCR && b == '\n' {
				r.afterCR = false
				continue
			}
			r.afterCR = b == '\r'
			if r.afterCR {
				b = '\n'
			}
			p[written] = b
			written++
		}
		if written != 0 || err != nil {
			return written, err
		}
		// A read containing only the LF half of a split CRLF is not EOF.
	}
}
