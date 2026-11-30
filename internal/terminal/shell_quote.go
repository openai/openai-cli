package terminal

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// QuoteProperties reports whether a value is shell-safe without quotes and contains controls.
func QuoteProperties(value string) (plain, control bool) {
	plain = value != ""
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./:-", r)) {
			plain = false
		}
		control = control || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
	}
	return
}

// FishQuote quotes one argument for fish.
func FishQuote(value string) string {
	if plain, _ := QuoteProperties(value); plain {
		return value
	}
	// Fish joins adjacent quoted and escaped fragments into one argument. Its
	// single quotes escape backslashes and quotes, unlike POSIX single quotes.
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(value); {
		r, size := utf8.DecodeRuneInString(value[i:])
		if r == utf8.RuneError && size == 1 {
			// Uppercase X preserves a raw byte even in older fish versions.
			fmt.Fprintf(&b, "'\\X%02x'", value[i])
			i++
			continue
		}
		i += size
		switch {
		case r == '\\' || r == '\'':
			b.WriteByte('\\')
			b.WriteRune(r)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029':
			fmt.Fprintf(&b, "'\\U%08x'", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// PowerShellQuote quotes one argument for PowerShell 7. It returns an empty
// string for invalid UTF-8: PowerShell's Unicode strings cannot preserve it.
func PowerShellQuote(value string) string {
	if !utf8.ValidString(value) {
		return ""
	}
	plain, control := QuoteProperties(value)
	if plain {
		return value
	}
	if !control && !strings.ContainsAny(value, "‘’‚‛“”„‟") {
		return "'" + strings.ReplaceAll(value, "'", "''") + "'"
	}
	// PowerShell also treats smart quotes as delimiters. Unicode escapes keep
	// them literal and keep control bytes out of terminal output.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch {
		case r == '`' || r == '$' || r == '"':
			b.WriteByte('`')
			b.WriteRune(r)
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' || r >= '\u2018' && r <= '\u201f':
			fmt.Fprintf(&b, "`u{%x}", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
