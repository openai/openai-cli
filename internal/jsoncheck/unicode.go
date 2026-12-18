// Package jsoncheck validates raw JSON before decoding can lose information.
package jsoncheck

import (
	"bytes"
	"strconv"
	"unicode/utf16"
	"unicode/utf8"
)

// ValidUnicode checks UTF-8 and surrogate pairs in a JSON value. The caller
// must also check JSON syntax. Decoders can replace malformed characters with
// U+FFFD, making distinct names, identifiers or cursors indistinguishable.
func ValidUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	for {
		i := bytes.IndexByte(raw, '\\')
		if i < 0 {
			return true
		}
		raw = raw[i:]
		if len(raw) < 2 {
			return false
		}
		if raw[1] != 'u' {
			raw = raw[2:] // Skip the entire escape, including escaped backslashes.
			continue
		}
		if len(raw) < 6 {
			return false
		}
		first, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if err != nil {
			return false
		}
		raw = raw[6:]
		if !utf16.IsSurrogate(rune(first)) {
			continue
		}
		if len(raw) < 6 || string(raw[:2]) != `\u` {
			return false
		}
		second, err := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if err != nil || utf16.DecodeRune(rune(first), rune(second)) == utf8.RuneError {
			return false
		}
		raw = raw[6:]
	}
}
