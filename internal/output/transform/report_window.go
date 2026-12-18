package transform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"

	"github.com/openai/openai-cli/internal/jsoncheck"
)

// ErrRepeatedReportBucket indicates that counting a bucket again could inflate a report.
var ErrRepeatedReportBucket = errors.New("repeated report bucket")

type reportWindow struct {
	start, end int64
	seen       map[[sha256.Size]byte]struct{}
}

// Check the original bytes before decoding can merge unrelated totals or
// change a continuation cursor by replacing malformed characters with U+FFFD.
func validateReportUnicode(ctx context.Context, raw []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !jsoncheck.ValidUnicode(raw) {
		return errors.New("invalid Unicode in report page")
	}
	return nil
}

// Older responses can omit the discriminator. An explicit error or a different
// object type is never evidence of an empty page or bucket.
func validateReportEnvelope(want string, object, failure json.RawMessage) error {
	if failure != nil && !bytes.Equal(failure, []byte("null")) {
		return errors.New("report contains an API error")
	}
	var kind string
	if object != nil && (json.Unmarshal(object, &kind) != nil || kind != want) {
		return errors.New("unexpected report object type")
	}
	return nil
}

// Some responses omit bucket metadata. Check each boundary the API supplies.
func (w *reportWindow) acceptBucket(raw, start, end json.RawMessage, hasResults bool) error {
	var from, to int64
	if start != nil && (bytes.Equal(start, []byte("null")) || json.Unmarshal(start, &from) != nil || from < w.start || from >= w.end) {
		return errors.New("invalid report bucket start time")
	}
	if end != nil && (bytes.Equal(end, []byte("null")) || json.Unmarshal(end, &to) != nil || to <= w.start || to > w.end) {
		return errors.New("invalid report bucket end time")
	}
	if start == nil || end == nil {
		return nil
	}
	if from >= to {
		return errors.New("report bucket end must follow its start")
	}
	// There is no bucket ID. A day can have distinct groups on different
	// pages, so only an exact replay of the entire nonempty bucket is
	// ambiguous. Keep a digest rather than retaining response bytes.
	if hasResults {
		if w.seen == nil {
			w.seen = make(map[[sha256.Size]byte]struct{})
		}
		digest := sha256.Sum256(raw)
		if _, repeated := w.seen[digest]; repeated {
			return ErrRepeatedReportBucket
		}
		w.seen[digest] = struct{}{}
	}
	return nil
}
