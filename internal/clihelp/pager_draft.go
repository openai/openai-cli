package clihelp

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// A cooperating zsh function owns the destination. Only the shell can safely
// put literal text into its next editing buffer.
type helpDraft struct {
	recovery                                      string
	probeDone                                     bool
	shortcutPending                               bool
	burst                                         probeBurst
	probeStart, probeInput                        time.Time
	early                                         []tea.Msg
	input                                         *helpDraftInput
	output                                        *os.File
	text                                          []byte
	enabled, typed, invalid, pasteActive, settled bool
	started, lastInput                            time.Time
}

// Once draft capture starts, leave everything after the terminal's reply in
// the original tty. In particular the shell can read the rest of a fast burst
// even if a character and the reply arrived in the same write.
type helpDraftInput struct {
	spill           []byte
	pasteInterrupt  bool
	lastRead        time.Time
	admissionAt     time.Time
	escapeStarted   time.Time
	heldEscapeAt    map[int]time.Time
	pendingAt       time.Time
	pendingSeparate bool
	cursorQueries   int
	cursorMatched   int
	probeEscape     probeEscapeState
	stopped         bool
	utf8Tail        []byte
	utf8At          time.Time
	fragmentStart   time.Time
	control         []byte
	editing         bool
	editUntil       time.Time
	keyReads        []draftKeyRead
	keyParser       ansi.Parser
	possibleAlt     bool
	keyPaste        bool
	ss3             *deferredSS3
	pastes          []draftPaste
	paste           []byte
	*os.File
	output                                      io.Writer
	mu                                          sync.Mutex
	enabled, probing, waiting, replied, inPaste bool
	pending                                     []byte
}

// Preserve input order through the decoder. Consecutive printable keys
// from one read share a byte count. A zero count is one nonprinting key.
type draftKeyRead struct {
	at, completed time.Time
	textBytes     int
}

// Keep a possible application-mode key separate from the cursor parser.
// A terminal reply can arrive between any two letters of a command.
type deferredSS3 struct {
	raw               []byte
	key               tea.KeyPressMsg
	escape, completed time.Time
}

// Pair each paste with its own opener even when a read completes several.
type draftPaste struct {
	start time.Time
	text  string
}

const (
	// Saving and restoring the cursor lets zsh recognize a delayed report
	// without interpreting ordinary keystrokes or moving the visible prompt.
	draftCursorQuery = "\x1b7\x1b[H\x1b[6n\x1b8"
	draftCursorReply = "\x1b[1;1R"
	// Ultraviolet also decodes the wire reply as F3. Forward the unambiguous
	// cursor report only after confirming the reply from the terminal.
	decodedCursorReply = "\x1b[?1;1R"
	encodedEscape      = "\x1b[27u"
	pasteOpener        = "\x1b[200~"
	pasteCloser        = "\x1b[201~"
)

func (r *helpDraftInput) beginProbe() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.probing = true
	r.cursorQueries = 1
}

// A lone ESC can start a fragmented position report. Allow a 400 ms split
// plus a probe interval for scheduling before starting the shell handoff.
const (
	probeEscapeTimeout = 600 * time.Millisecond
	probeInputIdle     = 200 * time.Millisecond
)

// A delayed byte may start the rest of a cursor report. Keep the key decision
// until the whole report matches or we must replay the prefix as literal text.
type probeEscapeState uint8

const (
	escapePending probeEscapeState = iota
	escapeSeparate
	escapeDelivered
)

// A timer can overtake events in Tea's decoder. Wait for the oldest
// pending key in this burst without moving the previous key's timestamp.
func (d *helpDraft) burstRemaining() time.Duration {
	left := probeInputIdle - time.Since(d.probeInput)
	if left > 0 || d.probeInput.IsZero() {
		return left
	}
	r := d.input
	r.mu.Lock()
	defer r.mu.Unlock()
	// Wake when lookahead ends. A full extra interval could swallow
	// the first keystroke of a new edit after the pager reached bottom.
	if r.ss3 != nil && r.ss3.escape.Sub(d.probeInput) < probeInputIdle {
		return max(time.Nanosecond, probeInputIdle-time.Since(r.ss3.completed))
	}
	if len(r.keyReads) > 0 && r.keyReads[0].at.Sub(d.probeInput) < probeInputIdle {
		return probeInputIdle
	}
	// A timely admission reply may itself still be in the decoder.
	// It decides admission once, without extending a navigation shortcut.
	if len(d.early) > 0 && !d.probeDone && !d.shortcutPending && !r.admissionAt.Before(d.probeInput) &&
		r.admissionAt.Sub(d.probeInput) < probeInputIdle {
		return probeInputIdle
	}
	if d.continuesEdit(d.probeInput, time.Now()) {
		return probeInputIdle
	}
	return 0
}

// A complete quit shortcut can settle after a lone Escape. If another
// byte arrives in time, it may still be part of a key in the same burst.
// Caller holds d.input.mu.
func (d *helpDraft) loneProbeEscape() bool {
	r := d.input
	return r.cursorMatched == 1 && (d.burst == navigationQuit || !r.editAtEscape())
}

// A gap inside a character, key or paste delimiter is not a new edit.
// Keep the first byte's time through the delivery of the complete event.
// Caller holds d.input.mu.
func (d *helpDraft) continuesEdit(last, now time.Time) bool {
	r := d.input
	if len(r.utf8Tail) > 0 && r.utf8At.Sub(last) < probeInputIdle {
		return true
	}
	if r.probeEscape != escapeDelivered && r.escapeStarted.Sub(last) < probeInputIdle {
		if len(r.control) > 0 || r.cursorMatched > 0 && (!d.loneProbeEscape() || now.Sub(r.escapeStarted) < probeEscapeTimeout) {
			return true
		}
	}
	if len(r.pending) > 0 && r.pendingAt.Sub(last) < probeInputIdle && !r.loneEscapeExpired(now) {
		return true
	}
	return len(r.pastes) > 0 && r.pastes[0].start.Sub(last) < probeInputIdle
}

func (d *helpDraft) expireProbe() (retry time.Duration, escape bool) {
	waitForReply := len(d.early) == 0 || d.burstRemaining() > 0
	r := d.input
	r.mu.Lock()
	defer r.mu.Unlock()
	if d.enabled {
		// A terminal that answered admission may ignore the next query.
		// Keep the prefix for a delayed reply or paste during handoff.
		if r.loneEscapeExpired(time.Now()) {
			return 0, true
		}
		return probeInputIdle, false
	}
	// Allow the full negotiation window while idle. After typing, fall
	// back to navigation promptly on a terminal that doesn't answer.
	const window = 2 * time.Second
	remaining := window - time.Since(d.probeStart)
	// Keep a reply read inside the window through its dispatch even if
	// the deadline tick wins the race with the decoder.
	if !d.probeDone && remaining <= 0 && !r.admissionAt.IsZero() && r.admissionAt.Sub(d.probeStart) < window {
		return probeInputIdle, false
	}
	if d.probeDone {
		// Navigation still holds ESC for split arrow keys, even after
		// the last reply. Keep expiring a lone ESC until the pager exits.
		remaining, waitForReply = probeEscapeTimeout, true
	}
	// Even a single ESC can belong to an incomplete editing key.
	// At idle, a delayed '[' may still start a cursor report.
	escape = d.loneProbeEscape() || r.cursorMatched > 1 && r.probeEscape == escapeSeparate && !r.editAtEscape()
	next := min(remaining, probeInputIdle)
	if escape {
		// End draft admission on time, but let navigation finish decoding
		// a fresh ESC. An arrow sequence can straddle the probe deadline.
		if left := probeEscapeTimeout - time.Since(r.lastRead); left > 0 {
			return max(0, min(next, left)), false
		}
		// Quit now, but keep the report prefix through the handoff. If the
		// terminal answers after we exit, zsh can resume it from marker r1.
		r.probeEscape = escapeDelivered
		return 0, true
	}
	if remaining > 0 && (waitForReply || r.cursorMatched > 1 || r.probing && r.cursorQueries == 0) {
		return next, false
	}
	// Keep partial reports intact across navigation and the handoff.
	return 0, false
}

// Even before draft admission, a cooperating shell can recover text read
// after a quit key. Keep using the same reader until the mouse reset settles.
func (r *helpDraftInput) active() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.enabled || r.probing
}

func (r *helpDraftInput) enableFraming() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.enabled = true
	r.probing = false
	// A read can end with the admission reply followed by ESC or ESC [.
	// Give the framed reader the same prefix and start time it would have
	// seen if that key had arrived one read later.
	if r.cursorQueries == 0 && r.cursorMatched > 0 {
		r.pending = append(r.pending, draftCursorReply[:r.cursorMatched]...)
		r.pendingAt, r.pendingSeparate = r.escapeStarted, r.probeEscape == escapeSeparate
		r.cursorMatched, r.probeEscape = 0, escapePending
		return r.queryEscape()
	}
	return nil
}

func (r *helpDraftInput) requestReply() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.waiting = true
	return r.queryCursor()
}

// Caller holds r.mu. The reply follows the rest of any queued paste.
func (r *helpDraftInput) queryEscape() error {
	if len(r.pending) == 1 && !r.inPaste && !r.waiting {
		return r.queryCursor()
	}
	return nil
}

func (r *helpDraftInput) queryCursor() error {
	r.cursorQueries++
	_, err := io.WriteString(r.output, draftCursorQuery)
	return err
}

func (r *helpDraftInput) loneEscapeExpired(now time.Time) bool {
	// A pending paste opener can belong to a rejected edit even when
	// we have no text to return. Do not hand its suffix to the shell.
	return !r.inPaste && len(r.pending) == 1 && !r.pendingAt.Before(r.editUntil) &&
		now.Sub(r.pendingAt) >= probeEscapeTimeout
}

// Withhold partial paste delimiters from Tea's escape-key timeout. A slow
// clipboard paste must arrive as a paste, even if its opener arrives in pieces.
func (r *helpDraftInput) frame(data []byte) []byte {
	out := make([]byte, 0, len(r.pending)+len(data))
	now := time.Now()
	if !r.inPaste && len(r.pending) == 1 && now.Sub(r.pendingAt) >= uv.DefaultEscTimeout {
		// Keep matching a possible paste or cursor reply, but no longer
		// combine an unmatched ESC with the next key as an Alt shortcut.
		r.pendingSeparate = true
	}
	for _, b := range data {
		delimiter := pasteOpener
		if r.inPaste {
			delimiter = pasteCloser
		}
		if b == delimiter[len(r.pending)] {
			if len(r.pending) == 0 {
				r.pendingAt, r.pendingSeparate = now, false
			}
			r.pending = append(r.pending, b)
			if len(r.pending) == len(delimiter) {
				out = r.releaseCursorPrefix(out)
				out = append(out, r.pending...)
				r.pending = r.pending[:0]
				if r.inPaste {
					r.pastes[len(r.pastes)-1].text = string(r.paste)
					r.paste = nil
				} else {
					// A paste opener can reach the reader before the idle
					// tick and its PasteStartMsg can arrive just afterward.
					r.pastes = append(r.pastes, draftPaste{start: r.pendingAt})
				}
				r.inPaste = !r.inPaste
				r.pasteInterrupt = false
			}
			continue
		}
		if r.inPaste {
			// Only the raw reader owns pasted bytes. Tea needs the two
			// delimiters, but decoding a control inside the payload could
			// swallow the closer or produce a second, premature PasteEnd.
			if b == 3 {
				r.pasteInterrupt = true
			}
			r.paste = append(r.paste, r.pending...)
			r.pending = r.pending[:0]
			if b == 0x1b {
				r.pending = append(r.pending, b)
			} else {
				r.paste = append(r.paste, b)
			}
			continue
		}
		prefix := r.pending
		if len(prefix) > 0 && r.cursorMatched == 0 && len(r.control) == 0 {
			r.escapeStarted = r.pendingAt
		}
		if len(prefix) > 0 && (r.pendingSeparate || len(prefix) == 1 && (b == 0x1b || b == 3)) {
			if len(prefix) > 1 || b == 'O' {
				// It may still be a complete cursor report, CSI or SS3 key.
				out = r.forwardByte(out, 0x1b)
				r.probeEscape, r.escapeStarted = escapeSeparate, r.pendingAt
			} else {
				out = r.releaseCursorPrefix(out)
				out = r.emitEscape(out, r.pendingAt)
			}
			prefix = prefix[1:]
		}
		for _, v := range prefix {
			out = r.forwardByte(out, v)
			if v == 0x1b && r.cursorMatched == 1 {
				// Starting a new report can flush a previous partial key.
				r.escapeStarted = r.pendingAt
			}
		}
		r.pending = r.pending[:0]
		if b == 0x1b {
			r.pendingAt, r.pendingSeparate = now, false
			r.pending = append(r.pending, b)
			continue
		}
		out = r.forwardByte(out, b)
	}
	return out
}

// The first byte determines which edit owns a split key. A later
// fragment can arrive well after the typing window closes.
// Caller holds r.mu.
func (r *helpDraftInput) editAtEscape() bool {
	return r.editing || r.escapeStarted.Before(r.editUntil)
}

// A cursor report can arrive in pieces. Give Tea the complete report in one
// read so its Escape timeout cannot turn the last bytes into command text.
func (r *helpDraftInput) forwardByte(out []byte, b byte) []byte {
	if len(r.control) == 0 && (r.cursorQueries > 0 || r.cursorMatched < 2) && b == draftCursorReply[r.cursorMatched] {
		r.cursorMatched++
		if r.cursorMatched < len(draftCursorReply) {
			return out
		}
		r.cursorMatched = 0
		r.probeEscape = escapePending
		r.cursorQueries--
		r.replied = r.waiting && r.cursorQueries == 0
		if r.replied && r.ss3 != nil {
			// A final handoff ends lookahead like an idle timeout.
			// Only zsh may read the bytes following this report.
			out = r.releaseSS3(out, false)
		}
		return append(out, decodedCursorReply...)
	}
	if r.ss3 != nil {
		// An adjacent printable suffix favors a command (OFFLINE=1).
		// A non-reply control or a pause confirms a standalone key.
		literal := r.cursorMatched == 0 && b >= ' ' && b != 0x7f && time.Since(r.ss3.completed) < probeInputIdle
		out = r.releaseSS3(out, literal)
	}
	// Keep CSI and SS3 together through their final byte. This also covers
	// SGR mouse reports when there is no outstanding cursor query.
	if r.cursorMatched == 1 && b == 'O' {
		if r.probeEscape == escapeDelivered {
			return append(r.releaseCursorPrefix(out), b)
		}
		r.control = append(r.control, '\x1b', 'O')
		r.cursorMatched = 0
		return out
	}
	if r.cursorMatched >= 2 {
		r.control = append(r.control, draftCursorReply[:r.cursorMatched]...)
		r.cursorMatched = 0
	}
	if len(r.control) > 0 && len(r.control) < 64 && b >= ' ' && b <= '~' {
		r.control = append(r.control, b)
		// SS3 has optional decimal modifiers and a single graphic
		// character. CSI accepts both parameters and intermediates.
		ss3 := r.control[1] == 'O'
		if ss3 && b >= '0' && b <= '9' {
			return out
		}
		var decoder uv.EventDecoder
		if !ss3 && b < 0x40 {
			// URxvt uses an otherwise intermediate '$' as a final
			// byte for shifted keys. Let the pinned decoder decide.
			if b != '$' {
				return out
			}
			n, event := decoder.Decode(r.control)
			if _, key := event.(uv.KeyPressEvent); !key || n != len(r.control) {
				return out
			}
			r.probeEscape = escapePending
		}
		idle := !r.editAtEscape()
		// Only a separate, idle Escape can precede a shell conditional.
		// Linux F1–F5 need one more byte, even when the reader has
		// framed the whole packet before Tea delivers its first key.
		if (!idle || r.probeEscape == escapePending) && string(r.control) == "\x1b[[" {
			r.probeEscape = escapePending
			return out
		}
		// Preserve complete controls, including key releases and combined
		// events such as Shift+F3 with a cursor position. During an edit
		// Tea also needs unknown controls so it can reject the draft.
		if r.probeEscape == escapeSeparate {
			n, event := decoder.Decode(r.control)
			if n != len(r.control) {
				return r.releaseCursorPrefix(out)
			}
			switch e := event.(type) {
			case uv.UnknownCsiEvent, uv.UnknownSs3Event, uv.UnknownEvent:
				if idle {
					return r.releaseCursorPrefix(out)
				}
			case uv.KeyPressEvent:
				// Once ESC is separate, OF may be End or the start
				// of OFFLINE. Defer every idle SS3 key on that same
				// boundary, regardless of the length of the pause.
				if ss3 && idle {
					r.probeEscape = escapePending
					r.ss3 = &deferredSS3{raw: r.control, key: tea.KeyPressMsg(e), escape: r.escapeStarted, completed: time.Now()}
					r.control = nil
					return out
				}
			}
			r.probeEscape = escapePending
		}
		return r.releaseCursorPrefix(out)
	}
	if r.cursorMatched == 1 && (b == 0x1b || b == 3) && r.probeEscape == escapePending {
		r.probeEscape = escapeSeparate
	}
	out = r.releaseCursorPrefix(out)
	if b == draftCursorReply[0] {
		r.cursorMatched = 1
		return out
	}
	return append(out, b)
}

// Associate only the Escape we synthesize with the original read. The
// same frame may also contain an explicit CSI 27 u from the terminal.
func (r *helpDraftInput) emitEscape(out []byte, at time.Time) []byte {
	if r.heldEscapeAt == nil {
		r.heldEscapeAt = make(map[int]time.Time)
	}
	r.heldEscapeAt[len(r.utf8Tail)+len(out)] = at
	return append(out, encodedEscape...)
}

func (r *helpDraftInput) releaseSS3(out []byte, literal bool) []byte {
	key := r.ss3
	r.ss3 = nil
	if literal {
		out = r.emitEscape(out, key.escape)
		return append(out, key.raw[1:]...)
	}
	return append(out, key.raw...)
}

// A mismatching key or a paste opener rules out the pending cursor report.
func (r *helpDraftInput) releaseCursorPrefix(out []byte) []byte {
	if r.ss3 != nil {
		out = r.releaseSS3(out, false)
	}
	prefix := r.control
	if r.cursorMatched > 0 {
		prefix = []byte(draftCursorReply[:r.cursorMatched])
	}
	// During handoff we read one byte at a time. An editing key can
	// straddle those reads but a wheel report cannot join two edits.
	if r.enabled && len(prefix) > 0 && r.probeEscape == escapePending &&
		!r.escapeStarted.After(r.lastRead) && !bytes.HasPrefix(prefix, []byte("\x1b[<")) {
		r.fragmentStart = r.escapeStarted
	}
	r.control = r.control[:0]
	if len(prefix) > 0 && r.probeEscape != escapePending {
		if r.probeEscape == escapeSeparate {
			out = r.emitEscape(out, r.escapeStarted)
		}
		prefix = prefix[1:]
	}
	r.cursorMatched, r.probeEscape = 0, escapePending
	return append(out, prefix...)
}

func (r *helpDraftInput) completeUTF8(data []byte) []byte {
	if len(r.utf8Tail) != 0 {
		data = append(r.utf8Tail, data...)
		r.utf8Tail = nil
		if utf8.FullRune(data) {
			r.fragmentStart = r.utf8At
			r.utf8At = time.Time{}
		}
	}
	for i := len(data) - 1; i >= 0 && i >= len(data)-utf8.UTFMax; i-- {
		if utf8.RuneStart(data[i]) {
			if !utf8.FullRune(data[i:]) {
				if r.utf8At.IsZero() {
					r.utf8At = time.Now()
				}
				r.utf8Tail = append([]byte(nil), data[i:]...)
				return data[:i]
			}
			break
		}
	}
	return data
}

// A read can contain both an editing key and the text it invalidates.
// Timestamp both before Tea dispatches either, even during admission.
func (r *helpDraftInput) trackKeyReads(data []byte, at time.Time) {
	escapes, frameSize := r.heldEscapeAt, len(data)
	r.heldEscapeAt = nil
	if len(data) == 0 {
		return
	}
	if at.Sub(r.lastRead) >= uv.DefaultEscTimeout {
		r.keyParser.Reset()
		r.possibleAlt = false
	}
	var decoder uv.EventDecoder
	for len(data) > 0 {
		// A new Escape starts another key unless it terminates an
		// existing control string. ESC ] followed by Up is Alt+] and Up.
		if data[0] == 0x1b && !bytes.HasPrefix(data, []byte("\x1b\\")) {
			r.keyParser.Reset()
			r.possibleAlt = false
		}
		// ESC ] alone is Alt+], but it can also open a terminal report.
		// Retract the tentative key if the string continues in time.
		if r.possibleAlt {
			r.keyReads = r.keyReads[:len(r.keyReads)-1]
			r.possibleAlt = false
		}
		if r.keyParser.State() == parser.EscapeState && data[0] >= utf8.RuneSelf {
			// Alt plus a UTF-8 character is one nonprinting key.
			_, n := utf8.DecodeRune(data)
			data = data[n:]
			r.keyParser.Reset()
			r.queueKey(at, 0)
			continue
		}
		// CSI and SS3 are already framed. OSC and other terminal strings
		// can span reads and must not leave timestamps for later keys.
		if data[0] == 0x1b && (len(data) == 1 || strings.IndexByte("]PX^_", data[1]) >= 0) {
			r.keyParser.Advance(data[0])
			data = data[1:]
			continue
		}
		if r.keyParser.State() != parser.GroundState {
			if r.keyParser.State() == parser.EscapeState && strings.IndexByte("]PX^_", data[0]) >= 0 && !r.keyPaste {
				r.queueKey(at, 0)
				r.possibleAlt = true
			}
			r.keyParser.Advance(data[0])
			data = data[1:]
			continue
		}
		n, event := decoder.Decode(data)
		if n <= 0 {
			break
		}
		readAt := at
		if held, ok := escapes[frameSize-len(data)]; ok {
			readAt = held
		}
		r.trackKeyEvent(event, readAt)
		data = data[n:]
	}
}

func (r *helpDraftInput) trackKeyEvent(event uv.Event, at time.Time) {
	switch e := event.(type) {
	case uv.PasteStartEvent:
		// One PasteMsg, regardless of the number of payload bytes.
		if !r.keyPaste {
			r.queueKey(at, 0)
		}
		r.keyPaste = true
	case uv.PasteEndEvent:
		// Tea emits the paste only after its closer. Use the opener for
		// ownership and the closer to time the following command.
		if r.keyPaste && len(r.keyReads) > 0 {
			r.keyReads[len(r.keyReads)-1].completed = at
		}
		r.keyPaste = false
	case uv.MultiEvent:
		for _, part := range e {
			r.trackKeyEvent(part, at)
		}
	case uv.KeyPressEvent:
		if !r.keyPaste {
			r.queueKey(at, len(e.Text))
		}
	case uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
		if !r.keyPaste {
			r.queueKey(at, 0)
		}
	}
}

func (r *helpDraftInput) queueKey(at time.Time, size int) {
	if size > 0 && len(r.keyReads) > 0 {
		last := &r.keyReads[len(r.keyReads)-1]
		if last.at == at && last.textBytes > 0 {
			last.textBytes += size
			return
		}
	}
	r.keyReads = append(r.keyReads, draftKeyRead{at: at, completed: at, textBytes: size})
}

func (r *helpDraftInput) Read(buf []byte) (int, error) {
	if len(buf) == 0 {
		return 0, nil
	}
	// Tea's Unix cancelable reader waits for readability before this call.
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.spill) > 0 {
		n := copy(buf, r.spill)
		r.spill = r.spill[n:]
		return n, nil
	}
	if !r.enabled && !r.probing {
		return r.File.Read(buf)
	}
	if r.replied || r.stopped {
		return 0, io.EOF
	}
	nread := max(1, (len(buf)-len(pasteOpener))/len(encodedEscape)) // reserve space for explicit Escape keys
	if r.waiting {
		// A cursor report is variable length. Stop on its final byte so the
		// caller can read the rest of that very same packet.
		nread = 1
	}
	n, err := r.File.Read(buf[:nread])
	if n == 0 {
		return n, err
	}
	now := time.Now()
	var framed []byte
	r.fragmentStart = time.Time{}
	if r.probing {
		if (len(r.control) > 0 || r.cursorMatched > 0) && r.probeEscape != escapeDelivered {
			r.fragmentStart = r.escapeStarted
		}
		// Use the decoder's own Alt-key window. Even a delayed '[' can
		// belong to either a cursor reply or the user's next command.
		if r.cursorMatched == 1 && r.probeEscape == escapePending && now.Sub(r.lastRead) >= uv.DefaultEscTimeout {
			r.probeEscape = escapeSeparate
		}
		// Bracketed paste is still disabled. Frame only the admission reply.
		queries := r.cursorQueries
		for _, b := range buf[:n] {
			framed = r.forwardByte(framed, b)
			if b == 0x1b && r.cursorMatched == 1 {
				r.escapeStarted = now
			}
		}
		if !r.waiting && r.cursorQueries < queries {
			r.admissionAt = now
		}
	} else {
		framed = r.frame(buf[:n])
	}
	framed = r.completeUTF8(framed)
	_, heldEscape := r.heldEscapeAt[0]
	first := len(r.keyReads)
	r.trackKeyReads(framed, now)
	// Keep the start of each interrupted key on its own queue entry.
	// A later read can complete another split key before Tea dispatches
	// the first one. Reports and standalone Escapes do not join edits.
	if !r.fragmentStart.IsZero() && first < len(r.keyReads) && !heldEscape &&
		!bytes.HasPrefix(framed, []byte(decodedCursorReply)) {
		r.keyReads[first].at = r.fragmentStart
	}
	r.lastRead = time.Now()
	if e := r.queryEscape(); e != nil {
		return 0, e
	}
	written := copy(buf, framed)
	r.spill = framed[written:]
	return written, err
}

func (r *helpDraftInput) pasteInProgress() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.partialInput()
}

func (r *helpDraftInput) partialInput() bool {
	// Only a committed quit lets zsh resume a tentative cursor report.
	// Otherwise even ESC [ may still be an editing key such as Left.
	return r.inPaste || r.ss3 != nil || len(r.pending) > 0 || len(r.utf8Tail) > 0 || len(r.control) > 0 ||
		r.cursorMatched > 0 && r.probeEscape != escapeDelivered
}

// Tea may still be decoding the last read when the idle tick arrives. Check
// the reader as well as the event stream and stop it before snapshotting the
// recovery marker, so a later shell command stays in the tty.
func (r *helpDraftInput) stopIfIdle(hasDraft bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.spill) != 0 || len(r.keyReads) != 0 || time.Since(r.lastRead) < probeInputIdle {
		return false
	}
	// With no draft the shell can resume a paste or reply from r1. With
	// text at stake this could be the start of an editing key, so wait.
	if !hasDraft {
		if r.loneEscapeExpired(time.Now()) && r.cursorMatched == 0 && len(r.control) == 0 {
			r.pending = nil
			r.cursorMatched, r.probeEscape = 1, escapeDelivered
		}
		if r.probing && r.cursorMatched == 1 && !r.editAtEscape() && time.Since(r.lastRead) >= probeEscapeTimeout {
			r.probeEscape = escapeDelivered
		}
	}
	if r.partialInput() {
		return false
	}
	r.stopped = true
	return true
}

// The shell can replay fixed terminal framing consumed before the handoff.
func (r *helpDraftInput) recoveryTag() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var tag string
	switch {
	case r.inPaste:
		tag = "p" + strconv.Itoa(len(r.pending))
	case len(r.pending) > 0:
		tag = "o" + strconv.Itoa(len(r.pending))
	}
	if r.cursorQueries > 0 {
		tag += "r"
		// Only a navigation quit commits ESC alone. After admission a
		// cancellation must account for the entire consumed report prefix.
		if r.probing && r.probeEscape == escapeDelivered && r.cursorMatched > 1 {
			tag += "1"
		}
		if r.cursorMatched > 0 {
			tag += strconv.Itoa(r.cursorMatched)
		}
	}
	return tag
}

func (r *helpDraftInput) canceledPaste() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.inPaste && r.pasteInterrupt && time.Since(r.lastRead) >= 200*time.Millisecond
}

func (r *helpDraftInput) receivedReply() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.replied
}

func (r *helpDraftInput) keyTime(msg tea.Msg) time.Time {
	_, completed := r.keyInterval(msg)
	return completed
}

// The first byte decides which edit owns a key. Its last byte starts
// the idle window for the next key. PasteStart only peeks at the opener.
func (r *helpDraftInput) keyInterval(msg tea.Msg) (time.Time, time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	var size int
	switch k := msg.(type) {
	case tea.KeyPressMsg:
		size = len(k.Text)
	case tea.PasteStartMsg:
		if len(r.keyReads) > 0 {
			return r.keyReads[0].at, r.keyReads[0].at
		}
		return now, now
	case tea.PasteMsg, uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
	default:
		return now, now
	}
	if len(r.keyReads) == 0 {
		return now, now
	}
	read := &r.keyReads[0]
	if (size == 0) != (read.textBytes == 0) {
		return now, now
	}
	read.textBytes -= size
	if read.textBytes <= 0 {
		r.keyReads = r.keyReads[1:]
		if r.possibleAlt && len(r.keyReads) == 0 {
			r.possibleAlt = false
			r.keyParser.Reset()
		}
	}
	return read.at, read.completed
}

func (r *helpDraftInput) takePaste(fallback string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.pastes) == 0 || len(r.pastes) == 1 && r.inPaste {
		return fallback
	}
	text := r.pastes[0].text
	r.pastes[0] = draftPaste{}
	r.pastes = r.pastes[1:]
	return text
}

func (d *helpDraft) textFor(msg tea.Msg) string {
	switch v := msg.(type) {
	case tea.KeyPressMsg:
		return v.Text
	case tea.PasteMsg:
		// The input decoder can normalize or discard embedded controls.
		// Validate the actual paste before staging any part of the command.
		raw := d.input.takePaste(v.Content)
		return strings.ReplaceAll(strings.ReplaceAll(raw, "\r\n", "\n"), "\r", "\n")
	}
	return ""
}

func (d *helpDraft) appendText(text string) {
	if !utf8.ValidString(text) {
		d.invalid = true
		return
	}
	for _, r := range text {
		if unicode.IsControl(r) && r != '\n' {
			d.invalid = true
			return
		}
	}
	if d.typed {
		d.text = append(d.text, text...)
	}
}

// Only the model can distinguish navigation from an edit. A raw read
// can contain both. Keep tentative and rejected edits active for one
// burst, and a valid draft active until the shell takes over.
func (d *helpDraft) recordEdit(at time.Time) {
	r := d.input
	r.mu.Lock()
	defer r.mu.Unlock()
	r.editing = d.typed && !d.invalid
	r.editUntil = time.Time{}
	if d.invalid || !d.enabled && d.burst != navigationPrefix {
		r.editUntil = at.Add(probeInputIdle)
	}
}

// Deliver an isolated navigation key without requiring another read.
func (r *helpDraftInput) idleSS3() (tea.KeyPressMsg, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ss3 == nil || time.Since(r.ss3.completed) < probeInputIdle {
		return tea.KeyPressMsg{}, false
	}
	key := r.ss3.key
	r.ss3 = nil
	return key, true
}

type draftProbeExpired struct{}
type navigationIdle struct{}
type checkDraftInput struct{}

// A cursor reply can fall anywhere in a burst. Track its classification
// incrementally so that "gq" quits but "jq ." and "GIT_TRACE=1" stay intact.
type probeBurst uint8

const (
	navigationPrefix probeBurst = iota
	navigationQuit
	commandText
)

func (m *helpPager) extendBurst(msg tea.Msg) probeBurst {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok || m.draft.burst != navigationPrefix {
		return commandText
	}
	switch k.String() {
	case "q", "Q", "G", "end":
		return navigationQuit
	case "g", "home":
		return navigationPrefix
	}
	keys := m.viewport.KeyMap
	if key.Matches(k, keys.Up, keys.Down, keys.PageUp, keys.PageDown,
		keys.HalfPageUp, keys.HalfPageDown, keys.Left, keys.Right) {
		return navigationPrefix
	}
	return commandText
}

func nextDraftProbe(after time.Duration) tea.Cmd {
	return tea.Tick(after, func(time.Time) tea.Msg { return draftProbeExpired{} })
}

// Once admission ends, printable input still needs a burst boundary. This
// timer is independent of the reader watching for a late cursor report.
func nextNavigationIdle(after time.Duration) tea.Cmd {
	return tea.Tick(after, func(time.Time) tea.Msg { return navigationIdle{} })
}

// Queue early text until the first cursor report selects the interactive mode.
// A terminal without cursor reports keeps the ordinary navigation key bindings.
func (m *helpPager) negotiateDraft(msg tea.Msg) (bool, tea.Cmd) {
	d := m.draft
	switch v := msg.(type) {
	case tea.CursorPositionMsg:
		if d.probeDone || v.X != 0 || v.Y != 0 {
			return true, nil
		}
		if len(d.early) == 0 {
			return true, m.replayDraftInput(true)
		}
		if d.burstRemaining() <= 0 {
			// A reply can beat the idle tick after the edit has expired.
			return true, m.replayDraftInput(false)
		}
		if d.burst == commandText {
			return true, m.replayDraftInput(true)
		}
		// Keep the probe tick alive for both prefixes and complete shortcuts.
		d.shortcutPending = true
		return true, nil
	case navigationIdle:
		if len(d.early) == 0 {
			return true, nil
		}
		if left := d.burstRemaining(); left > 0 {
			return true, nextNavigationIdle(left)
		}
		return true, m.replayDraftInput(false)
	case draftProbeExpired:
		if d.probeDone {
			return false, nil
		}
		if d.shortcutPending {
			if left := d.burstRemaining(); left > 0 {
				return true, nextDraftProbe(left)
			}
			// The burst still consists entirely of navigation keys. An
			// idle prefix like "g" must not close help before the next key.
			return true, m.replayDraftInput(false)
		}
		retry, escape := d.expireProbe()
		if retry > 0 {
			return true, nextDraftProbe(retry)
		}
		if escape {
			d.early = append(d.early, tea.KeyPressMsg{Code: tea.KeyEscape})
		} else if left := d.burstRemaining(); len(d.early) > 0 && left > 0 {
			// The two-second deadline ends admission, not a keystroke burst
			// in progress. Keep its suffix out of the shell handoff.
			d.probeDone = true
			return true, tea.Batch(nextDraftProbe(probeInputIdle), nextNavigationIdle(left))
		}
	case tea.MouseWheelMsg:
		if len(d.early) == 0 || d.burst != navigationPrefix {
			return false, nil
		}
		d.early = append(d.early, v)
		return true, m.replayDraftInput(false)
	case tea.PasteMsg, tea.KeyPressMsg, uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
		// Keep unknown edits between text fragments in order. collectDraft
		// must see them to reject a command we cannot reproduce faithfully.
		if _, paste := msg.(tea.PasteMsg); len(d.early) == 0 && !paste {
			k, ok := msg.(tea.KeyPressMsg)
			if !ok || !literalDraftKey(k) {
				return false, nil
			}
			// Initial q, Q and Space always select navigation. Still group
			// their printable suffix until idle, just like any other shortcut.
			if !startsHelpDraft(k) {
				d.probeDone = true
			}
		}
		if len(d.early) > 0 && d.burstRemaining() <= 0 {
			// A new key can beat the timer. Finish the previous burst first
			// so a command following a quit goes to the shell unchanged.
			previous := m.replayDraftInput(false)
			_, next := m.Update(msg)
			return true, tea.Batch(previous, next)
		}
		d.probeInput = d.input.keyTime(msg)
		prefix := d.burst == navigationPrefix
		d.burst = m.extendBurst(msg)
		d.recordEdit(d.probeInput)
		d.early = append(d.early, msg)
		if k, ok := msg.(tea.KeyPressMsg); ok {
			// A nonprinting navigation key resolves a printable prefix.
			// Replay both now, before either a timer or more input can
			// mistake the prefix for the beginning of a command.
			if d.burst == navigationPrefix && (!literalDraftKey(k) || d.probeDone) {
				return true, m.replayDraftInput(false)
			}
			switch k.String() {
			case "ctrl+c":
				m.interrupted = true
				return true, m.replayDraftInput(false)
			case "esc":
				if prefix {
					return true, m.replayDraftInput(false)
				}
			}
		}
		// Edits such as End stay in the burst. Only collectDraft can
		// invalidate an admitted draft. Navigation discards its own
		// suffix without poisoning the next shell edit.
		if d.shortcutPending && d.burst == commandText {
			return true, m.replayDraftInput(true)
		}
		if d.probeDone && len(d.early) == 1 {
			return true, nextNavigationIdle(probeInputIdle)
		}
		return true, nil
	default:
		return false, nil
	}
	return true, m.replayDraftInput(false)
}

func (m *helpPager) replayDraftInput(admit bool) tea.Cmd {
	d := m.draft
	first := !d.probeDone
	d.probeDone = true
	d.shortcutPending = false
	if admit {
		if m.writeErr = d.input.enableFraming(); m.writeErr != nil {
			return m.leave()
		}
		d.enabled = true
		if _, m.writeErr = io.WriteString(m.output, "\x1b[?2004h"); m.writeErr == nil {
			m.writeErr = m.draw()
		}
		if m.writeErr != nil {
			return m.leave()
		}
	}
	var cmds []tea.Cmd
	replay := m.navigate
	if admit {
		replay = m.Update
	}
	for _, early := range d.early {
		// Navigation can consume only a prefix of an unconfirmed command
		// (e.g. "jq" in "jq . response.json"). Never hand the remainder
		// of that same burst to zsh. New input still goes to collectDraft.
		if m.quitting {
			if !admit || m.writeErr != nil {
				break
			}
			m.collectDraft(early)
			continue
		}
		if _, cmd := replay(early); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	d.early = nil
	d.burst = navigationPrefix
	if !admit {
		d.recordEdit(time.Time{})
	}
	if admit && m.quitting && m.writeErr == nil {
		if !m.interrupted {
			cmds = append(cmds, m.finishUnconfirmedBurst(navigationIdle{}))
		} else {
			cmds = append(cmds, m.finishDraftInput())
		}
	}
	if first && !d.enabled && !m.quitting {
		cmds = append(cmds, nextDraftProbe(probeInputIdle))
	}
	return tea.Batch(cmds...)
}

func startsHelpDraft(key tea.KeyPressMsg) bool {
	return literalDraftKey(key) && key.Text != "q" && key.Text != "Q" && key.Text != " "
}

const draftLockModifiers = tea.ModCapsLock | tea.ModNumLock | tea.ModScrollLock

func literalDraftKey(key tea.KeyPressMsg) bool {
	return key.Text != "" && key.Mod&^(tea.ModShift|draftLockModifiers) == 0
}

func waitForDraftInput() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(time.Time) tea.Msg { return checkDraftInput{} })
}

func (m *helpPager) startDraft(text string) tea.Cmd {
	m.draft.typed = true
	m.draft.appendText(text)
	m.draft.recordEdit(time.Now())
	m.viewport.GotoBottom()
	m.finished = true
	m.writeErr = m.stopMouse()
	if m.writeErr == nil {
		m.writeErr = m.draw()
	}
	return m.leave()
}

// After replay, wait for the rest of the burst before handing the terminal
// back. Even a printable prefix can have an editing key queued behind it.
// Keep collecting valid drafts, discarding navigation and rejected edits.
func (m *helpPager) finishUnconfirmedBurst(msg tea.Msg) tea.Cmd {
	d := m.draft
	left := d.burstRemaining()
	// A rejected paste belongs to this burst until its closing delimiter.
	// Consume the raw record paired with PasteMsg even when discarding it.
	if d.pasteActive {
		left = probeInputIdle
	}
	if left <= 0 && d.invalid {
		// The rejected burst has finished. The handoff owns a fresh edit.
		d.invalid, d.typed, d.text = false, false, nil
		d.recordEdit(time.Time{})
	}
	switch v := msg.(type) {
	case navigationIdle:
		if left > 0 {
			return nextNavigationIdle(left)
		}
		return m.finishDraftInput()
	case tea.KeyPressMsg, tea.PasteStartMsg, tea.PasteMsg, tea.PasteEndMsg,
		uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
		if k, ok := v.(tea.KeyPressMsg); ok && k.String() == "ctrl+c" {
			d.input.keyTime(k)
			m.interrupted = true
			return m.finishDraftInput()
		}
		if left <= 0 {
			// The first key of a new edit can beat the idle timer.
			start := m.finishDraftInput()
			return tea.Batch(start, m.collectDraft(msg))
		}
		if d.enabled && !d.invalid {
			cmd := m.collectDraft(msg)
			d.probeInput = d.lastInput
			return cmd
		}
		switch v.(type) {
		case tea.PasteStartMsg:
			d.pasteActive = true
		case tea.PasteMsg:
			d.input.takePaste("")
		case tea.PasteEndMsg:
			d.pasteActive = false
			return nil
		}
		d.probeInput = d.input.keyTime(msg)
		// Reaching the bottom can start the exit before any discarded
		// text arrived. It still owns keys split across the handoff.
		if !d.enabled {
			d.burst = m.extendBurst(msg)
		}
		d.recordEdit(d.probeInput)
	}
	return nil
}

func (m *helpPager) finishDraftInput() tea.Cmd {
	d := m.draft
	if !d.enabled {
		d.burst = navigationPrefix
		d.recordEdit(time.Time{})
	}
	d.started = time.Now()
	d.lastInput = d.started
	m.writeErr = d.input.requestReply()
	if m.writeErr != nil {
		return tea.Quit
	}
	return waitForDraftInput()
}

func (m *helpPager) collectDraft(msg tea.Msg) tea.Cmd {
	d := m.draft
	switch msg.(type) {
	case tea.KeyPressMsg, tea.PasteStartMsg, tea.PasteMsg,
		uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
		if len(d.early) > 0 && d.enabled {
			// Replaying a burst after admission must not restart its clock.
			d.lastInput = d.probeInput
		} else {
			at, completed := d.input.keyInterval(msg)
			if d.invalid && !d.pasteActive && at.Sub(d.lastInput) >= probeInputIdle {
				d.input.mu.Lock()
				if !d.continuesEdit(d.lastInput, at) {
					d.invalid, d.typed, d.text = false, false, nil
				}
				d.input.mu.Unlock()
			}
			d.lastInput = completed
		}
		defer d.recordEdit(d.lastInput)
	}
	switch v := msg.(type) {
	case tea.CursorPositionMsg:
		if v.X == 0 && v.Y == 0 && d.input.receivedReply() && !d.pasteActive {
			d.settled = true
			return tea.Quit
		}
	case checkDraftInput:
		if !d.pasteActive && time.Since(d.lastInput) >= probeInputIdle && d.input.stopIfIdle(d.typed && !d.invalid) {
			d.recovery = d.input.recoveryTag()
			d.settled = true
			return tea.Quit
		}
		return waitForDraftInput()
	case tea.KeyPressMsg:
		mod := v.Mod &^ draftLockModifiers
		switch {
		case v.Code == 'c' && mod == tea.ModCtrl:
			m.interrupted = true
		case v.Code == tea.KeyEnter && mod == 0:
			d.appendText("\n")
		case literalDraftKey(v):
			d.typed = true
			d.appendText(v.Text)
		default:
			// Only zsh knows what its editing keys do. Omitting one
			// could stage a different command from the one the user typed.
			d.invalid = true
		}
	case uv.UnknownEvent, uv.UnknownCsiEvent, uv.UnknownSs3Event:
		d.invalid = true
	case tea.PasteStartMsg:
		d.pasteActive = true
	case tea.PasteEndMsg:
		d.pasteActive = false
	case tea.PasteMsg:
		d.typed = true
		d.appendText(d.textFor(v))
	}
	return nil
}
