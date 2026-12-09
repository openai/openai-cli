package readable

import (
	"io"
	"strings"

	"github.com/openai/openai-cli/internal/jsonview"
)

// EscapeDirectionalControls keeps trusted terminal styling intact.
func EscapeDirectionalControls(text string) string {
	return jsonview.EscapeDirectionalControls(text)
}

// InlineText escapes untrusted text for display on a single terminal line.
func InlineText(text string) string {
	return jsonview.SanitizeTerminalString(text)
}

// Text escapes terminal controls and directional marks while preserving ordinary
// newlines and tabs. It adds no newline and does not redact sensitive content.
func Text(text string) string {
	if !strings.ContainsAny(text, "\n\t") {
		return InlineText(text)
	}
	var b strings.Builder
	for {
		i := strings.IndexAny(text, "\n\t")
		if i < 0 {
			b.WriteString(InlineText(text))
			return b.String()
		}
		b.WriteString(InlineText(text[:i]))
		b.WriteByte(text[i])
		text = text[i+1:]
	}
}

// WriteText escapes terminal controls and writes one complete text result.
// It appends a newline only when the text does not already end with one.
func WriteText(out io.Writer, value string) error {
	text := Text(value)
	if !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	n, err := io.WriteString(out, text)
	if err == nil && n != len(text) {
		err = io.ErrShortWrite
	}
	return err
}
