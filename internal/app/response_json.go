package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/commands/audio"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// Generated handlers pass only gjson.ParseBytes(body) to ShowJSON. Objects
// and arrays keep the entire suffix, but scalars can lose trailing bytes and
// the parser skips more leading control characters than JSON permits.
type responseBounds struct {
	first, end int
}

type responseBoundsKey struct{}

func withResponseBounds(ctx context.Context) context.Context {
	return context.WithValue(ctx, responseBoundsKey{}, new(atomic.Pointer[responseBounds]))
}

func singleJSONResponse(cmd *cli.Command) bool {
	// Generated downloads declare --output. Streams and SDK pagers own
	// their own decoding, except when raw mode requests one page envelope.
	stream, _ := cmd.Value("stream").(*bool)
	if cmd.Value("output") != nil || cmd.Bool("stream") || stream != nil && *stream {
		return false
	}
	return cmd.Metadata[listPagerMetadata] != true || !pageFlags(cmd).hasCap || cmd.Root().String("format") == "raw"
}

func observeResponseBounds(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	dst, _ := req.Context().Value(responseBoundsKey{}).(*atomic.Pointer[responseBounds])
	if dst != nil && err == nil && res != nil && res.Body != nil && res.StatusCode >= 200 && res.StatusCode < 300 {
		res.Body = &responseBoundsReader{ReadCloser: res.Body, dst: dst, status: res.StatusCode}
	}
	return res, err
}

type responseBoundsReader struct {
	io.ReadCloser
	dst           *atomic.Pointer[responseBounds]
	status, total int
	bounds        responseBounds
}

func (r *responseBoundsReader) Read(p []byte) (int, error) {
	n, err := r.ReadCloser.Read(p)
	if n > 0 {
		const space = " \r\n\t"
		if r.bounds.end == 0 {
			r.bounds.first += n - len(bytes.TrimLeft(p[:n], space))
		}
		if stop := len(bytes.TrimRight(p[:n], space)); stop > 0 {
			r.bounds.end = r.total + stop
		}
		r.total += n
	}
	// Only an accepted, fully read response supplies bounds. Retries can
	// close unused bodies, and nested command actions have separate slots.
	if err == io.EOF {
		if r.total == 0 && (r.status == http.StatusNoContent || r.status == http.StatusResetContent) {
			r.dst.Store(nil)
		} else {
			bounds := r.bounds
			r.dst.Store(&bounds)
		}
	}
	return n, err
}

var errInvalidResponseJSON = errors.New("The API returned invalid JSON. Check the request status before trying again.")

func validateResponseJSON(res gjson.Result, opts ShowJSONOpts) error {
	if opts.Context == nil || opts.OutputKind != OutputResponse {
		return nil
	}
	src, _ := opts.Context.Value(responseBoundsKey{}).(*atomic.Pointer[responseBounds])
	if src == nil {
		return nil
	}
	bounds := src.Load()
	if bounds == nil {
		return nil
	}
	if err := opts.Context.Err(); err != nil {
		return err
	}
	// Locally constructed objects (e.g. a limits overview) can summarize
	// several requests. Only scalars need a check for a discarded suffix.
	if (res.Index == 0 || res.Index == bounds.first) &&
		(res.Type == gjson.JSON || res.Index+len(res.Raw) == bounds.end) &&
		utf8.ValidString(res.Raw) && validResponseValue(opts.Context, res.Raw) {
		return opts.Context.Err()
	}
	if err := opts.Context.Err(); err != nil {
		return err
	}
	if _, ok := audio.TextResult(opts.Context, opts.Operation, opts.OutputKind); ok {
		return nil
	}
	// Preserve operation-specific recovery without letting a projection
	// print an incomplete result or disclose a response field.
	if transformers.KeyInventoryResource(transformers.Route{Operation: opts.Operation, OutputKind: opts.OutputKind}) != "" {
		return transformers.ErrInvalidKeyInventoryResponse
	}
	if isSpendMutationResponse(opts) {
		if err := validateSpendMutationResponse(res, opts); err != nil {
			return err
		}
		return &spendMutationResponseError{cause: errInvalidResponseJSON}
	}
	return errInvalidResponseJSON
}

func validResponseValue(ctx context.Context, raw string) bool {
	if json.Valid([]byte(raw)) {
		return true
	}
	// encoding/json's scanner rejects nesting beyond 10,000 levels.
	// Retry only potential depth failures. Token tracks delimiters on
	// an explicit stack and uses the scanner only for scalar values.
	const scannerDepth = 10_000
	if strings.Count(raw, "[")+strings.Count(raw, "{") <= scannerDepth {
		return false
	}
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	depth := 0
	for ctx.Err() == nil {
		token, err := decoder.Token()
		if err != nil {
			return false
		}
		switch token {
		case json.Delim('['), json.Delim('{'):
			depth++
		case json.Delim(']'), json.Delim('}'):
			depth--
		}
		if depth == 0 {
			return strings.Trim(raw[decoder.InputOffset():], " \r\n\t") == ""
		}
	}
	return false
}
