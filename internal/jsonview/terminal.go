package jsonview

import (
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"
)

func directionalControl(r rune) bool {
	return r >= '\u061c' && (r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Bidi_Control, r))
}

// EscapeDirectionalControls quotes directional marks and line separators without
// changing terminal styling. The caller must handle untrusted terminal escapes.
func EscapeDirectionalControls(text string) string {
	return escapeRunes(text, directionalControl)
}

// EscapeTerminalJSON preserves structural JSON whitespace and existing escapes.
// Valid JSON permits literal DEL, C1 and directional controls within strings.
func EscapeTerminalJSON(text string) string {
	return escapeRunes(text, func(r rune) bool {
		return r >= 0x7f && (r <= 0x9f || directionalControl(r))
	})
}

func escapeRunes(text string, shouldEscape func(rune) bool) string {
	var b strings.Builder
	start := 0
	for i, r := range text {
		if r == utf8.RuneError {
			if _, width := utf8.DecodeRuneInString(text[i:]); width == 1 {
				b.WriteString(text[start:i])
				b.WriteString(`\ufffd`)
				start = i + 1
			}
			continue
		}
		if shouldEscape(r) {
			b.WriteString(text[start:i])
			fmt.Fprintf(&b, `\u%04x`, r)
			start = i + utf8.RuneLen(r)
		}
	}
	if start == 0 {
		return text
	}
	b.WriteString(text[start:])
	return b.String()
}

// SanitizeTerminalString escapes terminal controls and directional marks for a single display line.
func SanitizeTerminalString(s string) string {
	return sanitizeTerminalString(s, false)
}

func sanitizeTerminalString(s string, preserveLayout bool) string {
	var b strings.Builder
	for i, r := range s {
		escaped := terminalControlEscape(r)
		if preserveLayout && (r == '\n' || r == '\t') {
			escaped = ""
		}
		if b.Cap() == 0 && escaped == "" {
			if r != utf8.RuneError {
				continue
			}
			// Preserve range's existing normalization of malformed UTF-8.
			_, width := utf8.DecodeRuneInString(s[i:])
			if width != 1 {
				continue
			}
		}
		if b.Cap() == 0 {
			b.Grow(len(s))
			b.WriteString(s[:i])
		}
		if escaped == "" {
			b.WriteRune(r)
		} else {
			b.WriteString(escaped)
		}
	}
	if b.Cap() == 0 {
		return s
	}
	return b.String()
}

// WriteTerminalText streams untrusted terminal text while retaining newlines and tabs.
func WriteTerminalText(dst io.Writer, src io.Reader) error {
	w := &terminalTextWriter{dst: dst}
	var buffer [32 * 1024]byte
	for {
		n, readErr := src.Read(buffer[:])
		if err := w.writeChunk(buffer[:n], readErr != nil); err != nil {
			return err
		}
		if readErr != nil {
			if readErr == io.EOF {
				return nil
			}
			return readErr
		}
	}
}

// NewTerminalTextWriter escapes terminal text from a streaming producer. Close
// it to display a trailing incomplete rune. The destination remains open.
func NewTerminalTextWriter(dst io.Writer) io.WriteCloser {
	return &terminalTextWriter{dst: dst}
}

// WriteJSONStream quotes controls only for terminal display. Pass nonterminal
// writers through unchanged, including any record-level flush behavior.
func WriteJSONStream(dst io.Writer, terminal bool, produce func(io.Writer) error) error {
	if !terminal {
		return produce(dst)
	}
	w := &terminalTextWriter{dst: dst, json: true}
	if err := produce(w); err != nil {
		return err
	}
	return w.Close()
}

type terminalTextWriter struct {
	json    bool
	dst     io.Writer
	tail    [utf8.UTFMax]byte
	pending int
}

func (w *terminalTextWriter) Write(p []byte) (int, error) {
	if err := w.writeChunk(p, false); err != nil {
		return 0, err
	}
	return len(p), nil
}

// Batch streams flush after each complete record, before the next network read.
func (w *terminalTextWriter) Flush() error {
	if f, ok := w.dst.(interface{ Flush() error }); ok {
		return f.Flush()
	}
	return nil
}

func (w *terminalTextWriter) Close() error {
	return w.writeChunk(nil, true)
}

func (w *terminalTextWriter) writeChunk(data []byte, final bool) error {
	if w.pending > 0 {
		data = append(w.tail[:w.pending], data...)
		w.pending = 0
	}
	end := len(data)
	if !final {
		for i := max(0, end-utf8.UTFMax+1); i < end; i++ {
			if !utf8.FullRune(data[i:]) {
				end = i
				break
			}
		}
	}
	if end > 0 {
		text := string(data[:end])
		if w.json {
			text = EscapeTerminalJSON(text)
		} else {
			text = sanitizeTerminalString(text, true)
		}
		n, err := io.WriteString(w.dst, text)
		if err != nil {
			return err
		}
		if n != len(text) {
			return io.ErrShortWrite
		}
	}
	w.pending = copy(w.tail[:], data[end:])
	return nil
}

func terminalControlEscape(r rune) string {
	switch r {
	case '\b':
		return `\b`
	case '\f':
		return `\f`
	case '\n':
		return `\n`
	case '\r':
		return `\r`
	case '\t':
		return `\t`
	}
	// Escape remaining C0 controls, DEL, and C1 controls. These ranges include
	// ESC, BEL, and 8-bit CSI, which terminals can interpret as control
	// sequences when printed directly. Directional controls can reorder displayed labels.
	if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || directionalControl(r) {
		return fmt.Sprintf(`\u%04x`, r)
	}
	return ""
}
