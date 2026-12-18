// Package jsoncheck validates raw JSON before decoding can lose information.
package jsoncheck

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// ValidUnicode checks UTF-8 and surrogate pairs in a JSON value. The caller
// must also check JSON syntax. Decoders can replace malformed characters with
// U+FFFD, making distinct names, identifiers or cursors indistinguishable.
func ValidUnicode(raw []byte) bool {
	return CheckUnicode(context.Background(), raw) == nil
}

var errInvalidUnicode = errors.New("invalid Unicode in JSON")

// CheckUnicode also checks cancellation within long strings. Check UTF-8
// at rune boundaries, then scan bounded spans for complete escape sequences.
func CheckUnicode(ctx context.Context, raw []byte) error {
	const block = 32 << 10
	for data := raw; len(data) > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(data), block)
		for n < len(data) && n < block+utf8.UTFMax && !utf8.RuneStart(data[n]) {
			n++
		}
		if !utf8.Valid(data[:n]) {
			return errInvalidUnicode
		}
		data = data[n:]
	}
	for len(raw) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(len(raw), block)
		i := bytes.IndexByte(raw[:n], '\\')
		if i < 0 {
			raw = raw[n:]
			continue
		}
		raw = raw[i:]
		if len(raw) < 2 {
			return errInvalidUnicode
		}
		if raw[1] != 'u' {
			raw = raw[2:] // Skip the entire escape, including escaped backslashes.
			continue
		}
		if len(raw) < 6 {
			return errInvalidUnicode
		}
		first, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if err != nil {
			return errInvalidUnicode
		}
		raw = raw[6:]
		if !utf16.IsSurrogate(rune(first)) {
			continue
		}
		if len(raw) < 6 || string(raw[:2]) != `\u` {
			return errInvalidUnicode
		}
		second, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if err != nil || utf16.DecodeRune(rune(first), rune(second)) == utf8.RuneError {
			return errInvalidUnicode
		}
		raw = raw[6:]
	}
	return ctx.Err()
}
