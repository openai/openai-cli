package transform

import (
	"bytes"
	"encoding/json"
	"errors"
)

type reportWindow struct {
	start, end int64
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
func (w reportWindow) validateBucket(start, end json.RawMessage) error {
	var from, to int64
	if start != nil && (bytes.Equal(start, []byte("null")) || json.Unmarshal(start, &from) != nil || from < w.start || from >= w.end) {
		return errors.New("invalid report bucket start time")
	}
	if end != nil && (bytes.Equal(end, []byte("null")) || json.Unmarshal(end, &to) != nil || to <= w.start || to > w.end) {
		return errors.New("invalid report bucket end time")
	}
	if start != nil && end != nil && from >= to {
		return errors.New("report bucket end must follow its start")
	}
	return nil
}
