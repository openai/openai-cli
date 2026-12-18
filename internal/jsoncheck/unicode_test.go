package jsoncheck

import (
	"strings"
	"testing"
)

func TestValidUnicode(t *testing.T) {
	for _, raw := range []string{`{"é":"\ud834\uDD1e"}`, `["�","\uFFFD","\\uDC00"]`, `"\\\ud800\udc00"`} {
		if !ValidUnicode([]byte(raw)) {
			t.Errorf("rejected %q", raw)
		}
	}
	for _, raw := range []string{
		"\"\xff\"", `"\uD800"`, `"\uDC00"`, `"\uD800\ud800"`, `"\uDC00\ud800"`,
		`"\uD800\\uDC00"`, `["\uD800","\uDC00"]`, `{"\uDC00":null}`, `"\uD834\uDD1E\ud800"`,
		`\`, `\u`, `\u0`, `\u00`, `\u000`, `\uxxxx`, `\uD800\uxxxx`,
	} {
		if ValidUnicode([]byte(raw)) {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestUnicodeAcrossReadBoundaries(t *testing.T) {
	for offset := 0; offset < 16; offset++ {
		prefix := strings.Repeat("a", (32<<10)-offset)
		for _, suffix := range []string{"𝄞", `\\ud800`, `\\\ud834\udd1e`, `\ud834\udd1e`} {
			if !ValidUnicode([]byte(prefix + suffix)) {
				t.Fatalf("rejected valid %q at offset %d", suffix, offset)
			}
		}
		for _, suffix := range []string{"\xf0\x80\x80\x80", `\ud834`, `\\\udd1e`} {
			if ValidUnicode([]byte(prefix + suffix)) {
				t.Fatalf("accepted invalid %q at offset %d", suffix, offset)
			}
		}
	}
}
