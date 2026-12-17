package clihelp

import (
	"bytes"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestHelpDraftProbeSeparatesDelayedKeys(t *testing.T) {
	for _, tc := range []struct {
		name, next, want string
	}{
		{"separate quit keys", "q", encodedEscape + "q"},
		{"shell conditional", "[[ -d .git ]]", encodedEscape + "[[ -d .git ]]"},
		{"arrow key", "[B", "\x1b[B"},
		{"wheel up", "[<64;1;1M", "\x1b[<64;1;1M"},
		{"page down", "[6~", "\x1b[6~"},
		{"modified arrow", "[1;5D", "\x1b[1;5D"},
		{"application cursor", "OB" + draftCursorReply, decodedCursorReply},
		{"shell assignment", "OPENAI_BASE_URL=x", encodedEscape + "OPENAI_BASE_URL=x"},
		{"almost a cursor report", "[1;1x", encodedEscape + "[1;1x"},
		{"split cursor report", draftCursorReply[1:], decodedCursorReply},
		{"second Escape starts a report", draftCursorReply, encodedEscape + decodedCursorReply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			input := &helpDraftInput{File: reader}
			input.beginProbe()
			read := func(s string) string {
				t.Helper()
				if _, err := io.WriteString(writer, s); err != nil {
					t.Fatal(err)
				}
				var buf [128]byte
				n, err := input.Read(buf[:])
				if err != nil {
					t.Fatal(err)
				}
				return string(buf[:n])
			}
			if got := read("\x1bq"); got != "\x1bq" {
				t.Fatalf("changed Alt+q to %q", got)
			}
			if got := read("\x1b\x03"); got != encodedEscape+"\x03" {
				t.Fatalf("swallowed interrupt after Escape: %q", got)
			}
			if got := read("\x1b"); got != "" {
				t.Fatalf("prematurely forwarded %q", got)
			}
			input.lastRead = input.lastRead.Add(-120 * time.Millisecond)
			if got := read(tc.next); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.name == "application cursor" && (input.ss3 == nil || input.ss3.key.Code != tea.KeyDown) {
				t.Fatal("cursor reply lost the deferred Down key")
			}
		})
	}
}

func TestHelpDraftSS3AtEscapeBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, gap := range []time.Duration{
			uv.DefaultEscTimeout - time.Millisecond, uv.DefaultEscTimeout,
			120 * time.Millisecond, probeInputIdle - time.Millisecond, probeInputIdle,
		} {
			for _, name := range []string{"OFFLINE", "OPENAI", "ORANGE", "OBJC"} {
				r := &helpDraftInput{enabled: true}
				r.frame([]byte("\x1b"))
				time.Sleep(gap)
				var got []byte
				for _, b := range []byte(name) {
					got = append(got, r.frame([]byte{b})...)
				}
				want := encodedEscape + name
				if gap < uv.DefaultEscTimeout {
					want = "\x1b" + name
				}
				if string(got) != want {
					t.Fatalf("gap %v: got %q, want %q", gap, got, want)
				}
			}
		}
	})
}

func TestHelpDraftDelayedSS3(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &helpDraftInput{enabled: true}
		r.frame([]byte("\x1b"))
		time.Sleep(350 * time.Millisecond)
		got := r.frame([]byte("OA" + pasteOpener + "pwd" + pasteCloser))
		if string(got) != "\x1bOA"+pasteOpener+pasteCloser || r.takePaste("") != "pwd" {
			t.Fatalf("mixed the preceding Up key into paste framing: %q", got)
		}
		for _, suffix := range []string{"A", "F"} {
			r := &helpDraftInput{enabled: true}
			r.frame([]byte("\x1b"))
			time.Sleep(350 * time.Millisecond)
			r.frame([]byte("O"))
			time.Sleep(50 * time.Millisecond)
			if got := r.frame([]byte(suffix)); len(got) != 0 {
				t.Fatalf("committed ambiguous key before the next byte: %q", got)
			}
			time.Sleep(probeInputIdle - time.Millisecond)
			if _, ok := r.idleSS3(); ok {
				t.Fatal("committed a key while the command could still continue")
			}
			if suffix == "F" {
				if got := string(r.frame([]byte("FLINE=1"))); got != encodedEscape+"OFFLINE=1" {
					t.Fatalf("changed assignment to %q", got)
				}
			} else {
				time.Sleep(time.Millisecond)
				if k, ok := r.idleSS3(); !ok || k.Code != tea.KeyUp {
					t.Fatal("did not dispatch a standalone Up key")
				}
			}
			if _, ok := r.idleSS3(); ok || r.partialInput() {
				t.Fatal("kept a completed key")
			}
		}
	})
}

func TestHelpDraftSS3AcrossCursorReply(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for cut := 1; cut < len(draftCursorReply); cut++ {
			for _, suffix := range []string{"FLINE=1", ""} {
				r := &helpDraftInput{enabled: true, cursorQueries: 1}
				start := time.Now()
				r.frame([]byte("\x1b"))
				time.Sleep(120 * time.Millisecond)
				r.frame([]byte("OF" + draftCursorReply[:cut]))
				time.Sleep(probeInputIdle - time.Millisecond)
				got := r.frame([]byte(draftCursorReply[cut:] + suffix))
				r.trackKeyReads(got, time.Now())
				if suffix != "" {
					if string(got) != decodedCursorReply+encodedEscape+"OF"+suffix || r.keyTime(tea.KeyPressMsg{Code: tea.KeyEscape}) != start {
						t.Fatalf("reply split at %d changed command or Escape time: %q", cut, got)
					}
				} else {
					time.Sleep(time.Millisecond)
					if key, ok := r.idleSS3(); !ok || key.Code != tea.KeyEnd || string(got) != decodedCursorReply {
						t.Fatalf("reply split at %d delayed or lost End", cut)
					}
				}
				if r.partialInput() {
					t.Fatal("unfinished input after a matching reply")
				}
			}
		}
	})
}

func TestHelpDraftEscapeInAdmissionRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reader, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		defer writer.Close()
		m := newHelpPager("one\ntwo\nthree\n", 80, 2)
		r := &helpDraftInput{File: reader, output: io.Discard}
		m.draft = &helpDraft{input: r, probeStart: time.Now()}
		if err := m.draw(); err != nil {
			t.Fatal(err)
		}
		sent := time.Now()
		if _, err := io.WriteString(writer, draftCursorReply+"\x1b"); err != nil {
			t.Fatal(err)
		}
		var buf [128]byte
		n, err := r.Read(buf[:])
		if err != nil || string(buf[:n]) != decodedCursorReply || r.cursorMatched != 1 {
			t.Fatalf("expected reply and held Escape in one read, got %q, %v", buf[:n], err)
		}
		time.Sleep(50 * time.Millisecond)
		m.Update(tea.CursorPositionMsg{})
		if !m.draft.enabled || r.cursorMatched != 0 || string(r.pending) != "\x1b" || r.pendingAt != sent || r.cursorQueries != 1 {
			t.Fatal("admission lost the Escape, its timestamp or the follow-up query")
		}
		time.Sleep(probeEscapeTimeout - time.Since(sent) - time.Millisecond)
		if _, cmd := m.Update(draftProbeExpired{}); m.quitting || cmd == nil {
			t.Fatal("stopped watching Escape before the deadline")
		}
		time.Sleep(time.Millisecond)
		m.Update(draftProbeExpired{})
		if !m.quitting || !r.waiting {
			t.Fatal("Escape needed another key to quit")
		}
		time.Sleep(probeInputIdle)
		m.Update(checkDraftInput{})
		if !m.draft.settled || m.draft.recovery != "r1" {
			t.Fatalf("lost the tentative prefix: %q", m.draft.recovery)
		}
	})
}

func TestHelpDraftProbeReplaysPartialReportOnce(t *testing.T) {
	for _, state := range []probeEscapeState{escapeSeparate, escapeDelivered} {
		for end := 1; end < len(draftCursorReply); end++ {
			input := &helpDraftInput{probing: true, cursorQueries: 1, cursorMatched: 1, probeEscape: state}
			text := draftCursorReply[1:end] + "x"
			var got []byte
			for _, b := range []byte(text) {
				got = input.forwardByte(got, b)
			}
			want := text
			if state == escapeSeparate {
				want = encodedEscape + want
			}
			if string(got) != want || input.cursorMatched != 0 || input.probeEscape != escapePending {
				t.Fatalf("state %d prefix %d: got %q, want %q", state, end, got, want)
			}
		}
	}
}

func TestHelpDraftIdleHandoffLeavesNextReadForShell(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	input := &helpDraftInput{File: reader, probing: true, waiting: true, lastRead: time.Now()}
	if input.stopIfIdle(false) {
		t.Fatal("stopped before Tea could decode the last read")
	}
	input.lastRead = time.Now().Add(-time.Second)
	if !input.stopIfIdle(false) {
		t.Fatal("idle reader did not stop")
	}
	if _, err := io.WriteString(writer, "q"); err != nil {
		t.Fatal(err)
	}
	var buf [1]byte
	if n, err := input.Read(buf[:]); n != 0 || err != io.EOF {
		t.Fatalf("pager still reading after handoff: n=%d err=%v", n, err)
	}
	if _, err := io.ReadFull(reader, buf[:]); err != nil || buf[0] != 'q' {
		t.Fatalf("shell read %q, err=%v", buf, err)
	}
}

func TestHelpDraftProbeTimesOutLoneEscape(t *testing.T) {
	m := newHelpPager("one\ntwo\nthree\n", 80, 2)
	input := &helpDraftInput{output: io.Discard}
	m.draft = &helpDraft{input: input, probeStart: time.Now().Add(-time.Second)}
	input.beginProbe()
	input.cursorMatched = 1
	input.lastRead = time.Now().Add(100*time.Millisecond - probeEscapeTimeout)
	if retry, _ := m.draft.expireProbe(); retry <= 0 || retry > 100*time.Millisecond {
		t.Fatalf("expected another check at the Escape deadline, got %v", retry)
	}
	input.lastRead = time.Now().Add(-probeEscapeTimeout)
	input.cursorMatched = 2
	m.Update(draftProbeExpired{})
	if m.draft.probeDone || m.quitting {
		t.Fatal("fragmented cursor report mistaken for Escape")
	}
	input.cursorMatched = 1
	m.Update(draftProbeExpired{})
	if !m.draft.probeDone || !m.quitting || m.draft.started.IsZero() {
		t.Fatal("held Escape did not quit without another read")
	}
	m.draft.lastInput = time.Now().Add(-time.Second)
	m.Update(checkDraftInput{})
	if !m.draft.settled || m.draft.recovery != "r1" {
		t.Fatalf("lost cursor prefix on handoff: %q", m.draft.recovery)
	}
}

func TestHelpDraftEscapeAtProbeDeadline(t *testing.T) {
	for _, aged := range []bool{false, true} {
		m := newHelpPager("one\ntwo\nthree\n", 80, 2)
		input := &helpDraftInput{output: io.Discard}
		d := &helpDraft{input: input, probeStart: time.Now().Add(-2 * time.Second)}
		m.draft = d
		if err := m.draw(); err != nil {
			t.Fatal(err)
		}
		input.forwardByte(nil, '\x1b')
		input.lastRead = time.Now().Add(-10 * time.Millisecond)
		if aged {
			input.lastRead = time.Now().Add(-probeEscapeTimeout)
		}
		_, cmd := m.Update(draftProbeExpired{})
		if !d.probeDone || d.enabled || m.quitting != aged || cmd == nil {
			t.Fatalf("aged=%v probeDone=%v enabled=%v quitting=%v", aged, d.probeDone, d.enabled, m.quitting)
		}
		if !aged {
			got := input.forwardByte(nil, '[')
			got = input.forwardByte(got, 'B')
			if string(got) != "\x1b[B" {
				t.Fatalf("split Down became %q", got)
			}
		}
	}
}

func TestHelpDraftLoneEscapeAfterShortcut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, next := range []string{"", "O"} {
			m := newHelpPager("one\ntwo\nthree\nfour\n", 80, 3)
			r := &helpDraftInput{output: io.Discard}
			m.draft = &helpDraft{input: r, probeStart: time.Now()}
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			for _, c := range "jq" {
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
			r.escapeStarted = time.Now()
			r.forwardByte(nil, '\x1b')
			time.Sleep(uv.DefaultEscTimeout)
			r.probeEscape = escapeSeparate
			if next != "" {
				r.forwardByte(nil, next[0])
			}
			r.lastRead = time.Now()
			time.Sleep(probeEscapeTimeout)
			m.Update(draftProbeExpired{})
			if next == "" {
				if !m.quitting || !r.waiting {
					t.Fatal("quit shortcut stalled on a lone Escape")
				}
			} else if m.quitting || string(r.forwardByte(nil, 'R')) != "\x1bOR" {
				t.Fatal("split F3 was delivered as a separate edit")
			}
		}
	})
}

func TestHelpDraftProbeDeadlineInsideKey(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, key := range []string{"OR", "O2R", "[D", "[1;2R", "[3~", "[[A", "[<64;1;1M"} {
			for cut := 0; cut < len(key); cut++ {
				m := newHelpPager("one\ntwo\nthree\n", 80, 2)
				r := &helpDraftInput{output: io.Discard}
				m.draft = &helpDraft{input: r, probeStart: time.Now()}
				if err := m.draw(); err != nil {
					t.Fatal(err)
				}
				time.Sleep(2 * time.Second)
				m.Update(draftProbeExpired{})
				// After fallback j scrolls immediately. The following q
				// and its suffix must still form a single burst.
				for _, c := range "jq . file" {
					m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
				}
				r.escapeStarted = time.Now()
				r.forwardByte(nil, '\x1b')
				time.Sleep(uv.DefaultEscTimeout)
				r.probeEscape = escapeSeparate
				for _, b := range []byte(key[:cut]) {
					r.forwardByte(nil, b)
				}
				r.lastRead = time.Now()
				time.Sleep(probeEscapeTimeout)
				m.Update(draftProbeExpired{})
				m.Update(navigationIdle{})
				if m.quitting || r.probeEscape == escapeDelivered {
					t.Fatalf("expired %q after %d bytes", key, cut)
				}
				var got []byte
				for _, b := range []byte(key[cut:]) {
					got = r.forwardByte(got, b)
				}
				if string(got) != "\x1b"+key {
					t.Fatalf("split %q after %d bytes produced %q", key, cut, got)
				}
			}
		}
	})
}

func TestHelpDraftProbeDeadlineKeepsTentativeSuffix(t *testing.T) {
	for n := 2; n < len(draftCursorReply); n++ {
		input := &helpDraftInput{probing: true, cursorQueries: 1, cursorMatched: n, probeEscape: escapeSeparate}
		d := &helpDraft{input: input, probeStart: time.Now().Add(-3 * time.Second)}
		if retry, escape := d.expireProbe(); retry != 0 || !escape {
			t.Fatalf("prefix %d: expected Escape at deadline", n)
		}
		if tag := input.recoveryTag(); tag != "r1"+strconv.Itoa(n) {
			t.Fatalf("prefix %d: wrong tentative marker %q", n, tag)
		}
		if got := string(input.forwardByte(nil, 'x')); got != draftCursorReply[1:n]+"x" {
			t.Fatalf("prefix %d: wrong replay after Escape: %q", n, got)
		}
	}
}

func TestHelpDraftNavigationHandoff(t *testing.T) {
	for _, tc := range []struct {
		name   string
		quit   tea.KeyPressMsg
		queued bool
	}{
		{"queued Escape", tea.KeyPressMsg{Code: tea.KeyEscape}, true},
		{"queued End", tea.KeyPressMsg{Code: tea.KeyEnd}, true},
		{"q after fallback", tea.KeyPressMsg{Code: 'q', Text: "q"}, false},
		{"Escape after fallback", tea.KeyPressMsg{Code: tea.KeyEscape}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
			quitAndType := func() {
				m.Update(tc.quit)
				d.probeInput = time.Now().Add(-probeInputIdle)
				for _, r := range "git status" {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
			}
			if tc.queued {
				quitAndType()
			}
			d.probeInput = time.Now().Add(-time.Second)
			m.Update(draftProbeExpired{})
			if !tc.queued {
				quitAndType()
			}
			if !m.quitting || d.enabled || d.invalid || string(d.text) != "git status" {
				t.Fatalf("quitting=%v enabled=%v invalid=%v text=%q", m.quitting, d.enabled, d.invalid, d.text)
			}
			if !d.input.waiting || !d.input.probing || d.input.cursorQueries != 2 {
				t.Fatal("lost the outstanding cursor query during handoff")
			}
		})
	}
}

func TestHelpDraftUnconfirmedBurstNeverStagesSuffix(t *testing.T) {
	for _, text := range []string{"jq . response.json", "GIT_TRACE=1 git status", "gqgit status", "echo -q file"} {
		t.Run(text, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\nfour\nfive\nsix\n", 80, 3)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			for _, r := range text {
				m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			d.probeInput = time.Now().Add(-probeInputIdle)
			m.Update(draftProbeExpired{})
			if !m.quitting || d.enabled || d.typed || len(d.text) != 0 {
				t.Fatalf("quitting=%v enabled=%v typed=%v text=%q", m.quitting, d.enabled, d.typed, d.text)
			}
			// A distinct burst after quit still belongs to the shell.
			m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			if d.invalid || string(d.text) != "x" {
				t.Fatalf("lost subsequent input: invalid=%v text=%q", d.invalid, d.text)
			}
		})
	}
}

func TestHelpDraftBurstAcrossNavigationDeadline(t *testing.T) {
	for _, tc := range []struct{ before, after string }{
		{"jq", " . response.json"},
		{"jq<End>", " . response.json"},
		{"", "jq . response.json"},
		{"G", "IT_TRACE=1 git status"},
		{"", "query --help"},
	} {
		t.Run(tc.before+"|"+tc.after, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\nfour\nfive\nsix\n", 80, 3)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now().Add(-2 * time.Second)}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			keys := func(text string) {
				for _, r := range text {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
			}
			if tc.before == "jq<End>" {
				keys("jq")
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
			} else {
				keys(tc.before)
			}
			// The first keys arrived at 1.90 s. The probe ends at 2.00 s.
			d.probeInput = time.Now().Add(-100 * time.Millisecond)
			m.Update(draftProbeExpired{})
			if !d.probeDone || m.quitting {
				t.Fatal("deadline must end admission without splitting the burst")
			}
			// The rest arrives at 2.05 s, still inside the same burst.
			d.probeInput = time.Now().Add(-150 * time.Millisecond)
			keys(tc.after)
			m.Update(tea.CursorPositionMsg{})
			m.Update(navigationIdle{})
			if d.enabled || m.quitting {
				t.Fatal("late reply or premature timer ended burst")
			}
			d.probeInput = time.Now().Add(-probeInputIdle)
			m.Update(navigationIdle{})
			if !m.quitting || d.typed || len(d.text) != 0 {
				t.Fatalf("quitting=%v typed=%v text=%q", m.quitting, d.typed, d.text)
			}
			keys("pwd")
			if d.invalid || string(d.text) != "pwd" {
				t.Fatalf("lost the next edit: invalid=%v text=%q", d.invalid, d.text)
			}
		})
	}
}

func TestHelpDraftPendingReadAtNavigationIdle(t *testing.T) {
	for _, tc := range []struct {
		name string
		gap  time.Duration
		tick bool
	}{
		{"timer first", 80 * time.Millisecond, true},
		{"key first", 80 * time.Millisecond, false},
		{"separate edit", 250 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\nfour\n", 80, 3)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now().Add(-2 * time.Second)}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			keys := func(s string) {
				for _, r := range s {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
			}
			keys("jq")
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
			m.Update(draftProbeExpired{})
			// Tea has read the suffix, but hasn't sent its keys to Update yet.
			d.probeInput = time.Now().Add(-time.Second)
			suffix := " . response.json"
			if tc.gap >= probeInputIdle {
				suffix = "pwd"
			}
			d.input.trackKeyReads([]byte(suffix), d.probeInput.Add(tc.gap))
			if tc.tick {
				m.Update(navigationIdle{})
			}
			if tc.gap >= probeInputIdle {
				keys("pwd")
				if !m.quitting || d.invalid || string(d.text) != "pwd" {
					t.Fatalf("lost next command: %q", d.text)
				}
				return
			}
			keys(" . response.json")
			d.probeInput = time.Now().Add(-probeInputIdle)
			m.Update(navigationIdle{})
			if !m.quitting || d.typed || len(d.text) != 0 {
				t.Fatalf("quitting=%v, staged suffix %q", m.quitting, d.text)
			}
		})
	}
}

func TestHelpDraftAutomaticExitDuringBurst(t *testing.T) {
	for _, tc := range []struct {
		name string
		exit tea.Msg
	}{
		{"wheel", tea.MouseWheelMsg{Button: tea.MouseWheelDown}},
		{"resize", tea.WindowSizeMsg{Width: 80, Height: 10}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, tick := range []bool{false, true} {
				m := newHelpPager("one\ntwo\nthree\nfour\n", 80, 3)
				d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
				m.draft = d
				if err := m.draw(); err != nil {
					t.Fatal(err)
				}
				keys := func(text string) {
					for _, r := range text {
						m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
					}
				}
				keys("jq")
				_, cmd := m.Update(tc.exit)
				if !m.quitting || cmd == nil {
					t.Fatal("did not reach the bottom")
				}
				keys(" . response.json")
				m.Update(navigationIdle{})
				if d.typed || len(d.text) != 0 || d.input.waiting {
					t.Fatalf("handoff started inside an unconfirmed burst: %q", d.text)
				}
				d.probeInput = time.Now().Add(-probeInputIdle)
				if tick {
					m.Update(navigationIdle{})
				}
				keys("pwd")
				if !d.input.waiting || d.invalid || string(d.text) != "pwd" {
					t.Fatalf("tick=%v waiting=%v invalid=%v text=%q", tick, d.input.waiting, d.invalid, d.text)
				}
			}
		})
	}
}

func TestHelpDraftReplayKeepsPartialReply(t *testing.T) {
	m := newHelpPager("one\ntwo\nthree\n", 80, 2)
	d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now().Add(-3 * time.Second)}
	m.draft = d
	if err := m.draw(); err != nil {
		t.Fatal(err)
	}
	d.input.cursorMatched = 4
	d.early = []tea.Msg{tea.KeyPressMsg{Code: 'g', Text: "g"}, tea.KeyPressMsg{Code: 'q', Text: "q"}}
	m.Update(draftProbeExpired{})
	if !m.quitting || d.input.cursorMatched != 4 || d.input.cursorQueries != 2 {
		t.Fatal("navigation replay lost the initial cursor prefix")
	}
	var got []byte
	for _, b := range []byte("1Rgit status") {
		got = d.input.forwardByte(got, b)
	}
	if string(got) != decodedCursorReply+"git status" {
		t.Fatalf("cursor suffix reached the next command: %q", got)
	}
}

func TestHelpDraftProbeKeepsQuitLettersInCommand(t *testing.T) {
	for _, tc := range []struct{ before, after string }{
		{"git log -q", ""},
		{"jq . response.json", ""},
		{"GIT_TRACE=1 git status", ""},
		{"g", "it status"},
		{"g ", "status"},
		{"j", "q . response.json"},
		{"jq", " . response.json"},
		{"G", "IT_TRACE=1 git status"},
	} {
		t.Run(tc.before, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			for _, r := range tc.before {
				m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			m.Update(tea.CursorPositionMsg{})
			if tc.after != "" {
				m.Update(draftProbeExpired{})
				if !d.shortcutPending || m.quitting {
					t.Fatal("cursor reply ended the typing window")
				}
			}
			for _, r := range tc.after {
				m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			}
			if !d.enabled || string(d.text) != tc.before+tc.after {
				t.Fatalf("lost queued text: %q", d.text)
			}
		})
	}
}

func TestHelpDraftSeparateNavigationAndEditEscapes(t *testing.T) {
	for _, admit := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			reader, writer, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			defer writer.Close()
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			r := &helpDraftInput{File: reader, output: io.Discard}
			m.draft = &helpDraft{input: r, probeStart: time.Now()}
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			feed := func(s string) string {
				t.Helper()
				var out strings.Builder
				var buf [128]byte
				for i := 0; i < len(s); i++ {
					if _, err := io.WriteString(writer, s[i:i+1]); err != nil {
						t.Fatal(err)
					}
					n, err := r.Read(buf[:])
					if err != nil {
						t.Fatal(err)
					}
					out.Write(buf[:n])
				}
				return out.String()
			}
			if admit {
				if feed(draftCursorReply) != decodedCursorReply {
					t.Fatal("missed admission reply")
				}
				m.Update(tea.CursorPositionMsg{})
			}
			keys := func(text string) {
				for _, c := range text {
					m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
				}
			}
			// The reader holds each bare ESC until the next read rules
			// out a cursor report. The first quits, the second rejects.
			escape := func(gap time.Duration, next string) {
				t.Helper()
				sent := time.Now()
				if feed("\x1b") != "" {
					t.Fatal("premature Escape")
				}
				time.Sleep(gap)
				if got := feed(next); got != encodedEscape+next {
					t.Fatalf("held Escape changed input to %q", got)
				}
				if len(r.keyReads) == 0 || r.keyReads[0].at != sent {
					t.Fatal("lost original Escape timestamp")
				}
				m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
				keys(next)
			}
			escape(350*time.Millisecond, "jq")
			if !m.quitting || string(m.draft.text) != "jq" || len(r.keyReads) != 0 {
				t.Fatal("navigation did not retire the first Escape")
			}
			time.Sleep(50 * time.Millisecond)
			escape(100*time.Millisecond, " . response.json")
			if !m.draft.invalid || len(r.keyReads) != 0 {
				t.Fatal("second Escape must reject the entire edit")
			}
		})
	}
}

func TestHelpDraftRejectedHandoffWaitsForSuffix(t *testing.T) {
	for _, prefix := range []string{"", " -r"} {
		t.Run("jq"+prefix, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newHelpPager("one\ntwo\nthree\nfour\n", 80, 3)
				d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
				m.draft = d
				if err := m.draw(); err != nil {
					t.Fatal(err)
				}
				keys := func(s string) {
					for _, r := range s {
						m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
					}
				}
				time.Sleep(100 * time.Millisecond)
				keys("jq")
				time.Sleep(50 * time.Millisecond)
				m.Update(tea.CursorPositionMsg{})
				time.Sleep(30 * time.Millisecond)
				keys(prefix)
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
				time.Sleep(40 * time.Millisecond)
				if d.input.waiting || !d.invalid {
					t.Fatal("requested handoff inside a rejected edit")
				}
				time.Sleep(40 * time.Millisecond)
				keys(" . response.json")
				time.Sleep(probeInputIdle - time.Millisecond)
				m.Update(navigationIdle{})
				if d.input.waiting {
					t.Fatal("split the burst before the suffix went idle")
				}
				time.Sleep(time.Millisecond)
				m.Update(navigationIdle{})
				if !d.input.waiting {
					t.Fatal("handoff did not start after 200 ms of inactivity")
				}
				keys("pwd")
				if !d.input.waiting || d.invalid || string(d.text) != "pwd" {
					t.Fatalf("wrong handoff: waiting=%v invalid=%v text=%q", d.input.waiting, d.invalid, d.text)
				}
			})
		})
	}
}

// Feed one terminal write through the actual reader. During handoff
// it reads a byte at a time to stop precisely at the final reply.
func draftPipe(t *testing.T, r *helpDraftInput) func(string) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		reader.Close()
		writer.Close()
	})
	r.File = reader
	return func(text string) string {
		t.Helper()
		if _, err := io.WriteString(writer, text); err != nil {
			t.Fatal(err)
		}
		var buf [128]byte
		var out strings.Builder
		reads := 1
		if r.waiting {
			reads = len(text)
		}
		for range reads {
			n, err := r.Read(buf[:])
			if err != nil {
				t.Fatal(err)
			}
			out.Write(buf[:n])
		}
		return out.String()
	}
}

func TestHelpDraftSplitPasteAtBottom(t *testing.T) {
	for cut := 1; cut < len(pasteOpener); cut++ {
		synctest.Test(t, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 3)
			r := &helpDraftInput{output: io.Discard}
			m.draft = &helpDraft{input: r, probeStart: time.Now()}
			read := draftPipe(t, r)
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			read(" jq " + pasteOpener[:cut])
			for _, c := range " jq " {
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
			time.Sleep(1200 * time.Millisecond)
			read(pasteOpener[cut:] + "pwd" + pasteCloser[:cut])
			time.Sleep(time.Millisecond)
			read(pasteCloser[cut:] + "x")
			time.Sleep(probeInputIdle)
			m.Update(navigationIdle{})
			m.Update(tea.PasteStartMsg{})
			m.Update(tea.PasteMsg{Content: "pwd"})
			m.Update(tea.PasteEndMsg{})
			m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			time.Sleep(probeInputIdle)
			m.Update(navigationIdle{})
			if !r.waiting || m.draft.typed || len(r.keyReads) != 0 {
				t.Fatalf("cut=%d waiting=%v text=%q", cut, r.waiting, m.draft.text)
			}
		})
	}
}

func TestHelpDraftEditAfterQueuedPaste(t *testing.T) {
	for _, handoff := range []bool{false, true} {
		for _, gap := range []time.Duration{150 * time.Millisecond, probeInputIdle} {
			synctest.Test(t, func(t *testing.T) {
				m := newHelpPager("one\ntwo\nthree\n", 80, 2)
				r := &helpDraftInput{enabled: true, output: io.Discard}
				d := &helpDraft{enabled: true, typed: true, input: r, probeInput: time.Now()}
				m.draft, m.quitting = d, true
				read := draftPipe(t, r)
				if handoff {
					m.finishDraftInput()
				}
				m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
				time.Sleep(50 * time.Millisecond)
				read(pasteOpener)
				time.Sleep(250 * time.Millisecond)
				read("bad" + pasteCloser)
				time.Sleep(gap)
				read("pwd")
				m.Update(tea.PasteStartMsg{})
				m.Update(tea.PasteMsg{Content: "bad"})
				m.Update(tea.PasteEndMsg{})
				for _, c := range "pwd" {
					m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
				}
				if gap < probeInputIdle && !d.invalid || gap >= probeInputIdle && (d.invalid || string(d.text) != "pwd") {
					t.Fatalf("handoff=%v gap=%v invalid=%v text=%q", handoff, gap, d.invalid, d.text)
				}
			})
		}
	}
}

func TestHelpDraftAdmissionAfterResize(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newHelpPager("one\ntwo\nthree\n", 80, 2)
		r := &helpDraftInput{output: io.Discard}
		m.draft = &helpDraft{input: r, probeStart: time.Now()}
		read := draftPipe(t, r)
		if err := m.draw(); err != nil {
			t.Fatal(err)
		}
		read("x")
		m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 10})
		time.Sleep(50 * time.Millisecond)
		read(draftCursorReply)
		m.Update(tea.CursorPositionMsg{})
		time.Sleep(time.Second)
		m.Update(navigationIdle{})
		if !r.waiting {
			t.Fatal("reply after reaching bottom blocked handoff")
		}
	})
}

func TestHelpDraftAdmissionUsesReadTime(t *testing.T) {
	for _, gap := range []time.Duration{50 * time.Millisecond, probeInputIdle} {
		synctest.Test(t, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			r := &helpDraftInput{output: io.Discard}
			m.draft = &helpDraft{input: r, probeStart: time.Now()}
			read := draftPipe(t, r)
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			// The reply can precede the deadline and still arrive at the
			// model after both the idle and deadline ticks.
			time.Sleep(1900 * time.Millisecond)
			const command = "GIT_TRACE=1"
			read(command)
			for _, c := range command {
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
			time.Sleep(gap)
			read(draftCursorReply)
			time.Sleep(time.Second)
			m.Update(draftProbeExpired{})
			m.Update(tea.CursorPositionMsg{})
			if (string(m.draft.text) == command) != (gap < probeInputIdle) {
				t.Fatalf("admission at %v left %q", gap, m.draft.text)
			}
		})
	}
}

func TestHelpDraftQueuedEscapeBeforeAdmission(t *testing.T) {
	// A held Escape and an explicit CSI 27 u produce identical bytes.
	// A held Escape keeps its own time. A split key owns its suffix.
	for cut := 0; cut < len(encodedEscape); cut++ {
		synctest.Test(t, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			r := &helpDraftInput{output: io.Discard}
			m.draft = &helpDraft{input: r, probeStart: time.Now()}
			read := draftPipe(t, r)
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			if read("x") != "x" {
				t.Fatal("lost prefix")
			}
			m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			time.Sleep(150 * time.Millisecond)
			first, rest := "\x1b", ""
			if cut > 0 {
				first, rest = encodedEscape[:cut], encodedEscape[cut:]
			}
			if read(first) != "" {
				t.Fatal("premature Escape")
			}
			if cut == 0 {
				time.Sleep(150 * time.Millisecond)
			} else {
				time.Sleep(300 * time.Millisecond)
			}
			if read(rest+"pwd"+draftCursorReply) != encodedEscape+"pwd"+decodedCursorReply {
				t.Fatal("expected Escape, text and admission together")
			}
			m.Update(draftProbeExpired{})
			m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			for _, c := range "pwd" {
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
			m.Update(tea.CursorPositionMsg{})
			if !m.draft.invalid || !m.quitting || r.waiting {
				t.Fatalf("split edit before Escape: %q, invalid=%v", m.draft.text, m.draft.invalid)
			}
			time.Sleep(probeInputIdle)
			m.Update(navigationIdle{})
			if !r.waiting || m.draft.typed || len(m.draft.text) != 0 {
				t.Fatalf("handoff after rejected edit: waiting=%v text=%q", r.waiting, m.draft.text)
			}
		})
	}
}

func TestHelpDraftExplicitAndHeldEscape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &helpDraftInput{enabled: true, output: io.Discard}
		read := draftPipe(t, r)
		first := time.Now()
		if read(encodedEscape) != encodedEscape {
			t.Fatal("changed explicit Escape")
		}
		time.Sleep(100 * time.Millisecond)
		second := time.Now()
		if read("\x1b") != "" {
			t.Fatal("premature Escape")
		}
		time.Sleep(100 * time.Millisecond)
		if read("a") != encodedEscape+"a" {
			t.Fatal("lost held Escape")
		}
		time.Sleep(probeInputIdle)
		if r.stopIfIdle(false) {
			t.Fatal("idle check overtook queued keys")
		}
		for _, want := range []time.Time{first, second} {
			if r.keyTime(tea.KeyPressMsg{Code: tea.KeyEscape}) != want {
				t.Fatal("consumed the wrong Escape timestamp")
			}
		}
		r.keyTime(tea.KeyPressMsg{Code: 'a', Text: "a"})
		if !r.stopIfIdle(false) {
			t.Fatal("finished keys prevented idle handoff")
		}
	})
}

func TestHelpDraftInterruptDuringReplay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newHelpPager("one\ntwo\nthree\n", 80, 2)
		r := &helpDraftInput{enabled: true, output: io.Discard}
		m.draft = &helpDraft{input: r, enabled: true, typed: true, probeInput: time.Now()}
		m.quitting = true
		read := draftPipe(t, r)
		read("\x03")
		m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
		time.Sleep(probeInputIdle)
		m.Update(checkDraftInput{})
		if !m.interrupted || !m.draft.settled {
			t.Fatal("Ctrl+C required another terminal reply")
		}
	})
}

func TestHelpDraftQueuedEditingKeys(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  string
		gap  time.Duration
	}{
		{"Escape and text released together", "\x1b", 195 * time.Millisecond},
		{"queued Alt", "\x1bb", 70 * time.Millisecond},
		{"fresh edit after Alt", "\x1bb", probeInputIdle},
		{"ambiguous Alt", "\x1b]", 70 * time.Millisecond},
		{"fresh edit after ambiguous Alt", "\x1bX", probeInputIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newHelpPager("one\ntwo\nthree\n", 80, 2)
				r := &helpDraftInput{output: io.Discard, enabled: true}
				d := &helpDraft{input: r, enabled: true, typed: true, text: []byte("echo bad"), probeInput: time.Now()}
				m.draft, m.quitting = d, true
				read := draftPipe(t, r)
				if tc.key == "\x1b" {
					m.finishDraftInput()
					if read(tc.key) != "" {
						t.Fatal("premature Escape")
					}
					time.Sleep(tc.gap)
					if read("p") != encodedEscape+"p" {
						t.Fatal("expected Escape and p together")
					}
					time.Sleep(10 * time.Millisecond)
					m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
					if read("wd") != "wd" {
						t.Fatal("changed suffix")
					}
				} else {
					m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
					time.Sleep(180 * time.Millisecond)
					if read(tc.key) != tc.key {
						t.Fatal("changed Alt key")
					}
					time.Sleep(20 * time.Millisecond)
					m.Update(navigationIdle{})
					if r.waiting || !d.invalid {
						t.Fatal("idle tick overtook Alt key")
					}
					time.Sleep(30 * time.Millisecond)
					var decoder uv.EventDecoder
					_, event := decoder.Decode([]byte(tc.key))
					m.Update(tea.KeyPressMsg(event.(uv.KeyPressEvent)))
					time.Sleep(tc.gap - uv.DefaultEscTimeout)
					if read("pwd") != "pwd" {
						t.Fatal("changed text")
					}
				}
				for _, c := range "pwd" {
					m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
				}
				if tc.gap < probeInputIdle {
					if !d.invalid {
						t.Fatalf("staged suffix %q", d.text)
					}
				} else if d.invalid || string(d.text) != "pwd" {
					t.Fatalf("lost separate edit, invalid=%v text=%q", d.invalid, d.text)
				}
				if len(r.keyReads) > 0 {
					t.Fatal("stale key timestamp")
				}
			})
		})
	}
}

func TestHelpDraftRejectedEditUsesReadTime(t *testing.T) {
	for _, handoff := range []bool{false, true} {
		for _, gap := range []time.Duration{195 * time.Millisecond, probeInputIdle} {
			synctest.Test(t, func(t *testing.T) {
				m := newHelpPager("one\ntwo\nthree\n", 80, 2)
				r := &helpDraftInput{output: io.Discard, enabled: true}
				d := &helpDraft{input: r, enabled: true, typed: true, text: []byte("echo bad"), probeInput: time.Now()}
				m.draft, m.quitting = d, true
				if handoff {
					m.finishDraftInput()
				}
				m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
				read := draftPipe(t, r)
				time.Sleep(gap)
				read("p")
				time.Sleep(205*time.Millisecond - gap)
				// A later read and an idle tick can both overtake p.
				read("wd")
				if handoff {
					m.Update(checkDraftInput{})
				} else {
					m.Update(navigationIdle{})
				}
				for _, c := range "pwd" {
					m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
					// w and d arrived together before another scheduling pause.
					if c == 'w' {
						time.Sleep(probeInputIdle)
					}
				}
				if gap < probeInputIdle {
					if !d.invalid {
						t.Fatalf("handoff=%v: staged rejected suffix %q", handoff, d.text)
					}
				} else if d.invalid || string(d.text) != "pwd" {
					t.Fatalf("handoff=%v: lost separate edit, invalid=%v text=%q", handoff, d.invalid, d.text)
				}
			})
		}
	}
}

func TestHelpDraftAltBeforeArrow(t *testing.T) {
	for _, intro := range []string{"]", "X", "P", "^", "_"} {
		for _, split := range []bool{true, false} {
			r := &helpDraftInput{}
			now := time.Now()
			r.lastRead = now
			if split {
				r.trackKeyReads([]byte("\x1b"+intro), now)
				r.trackKeyReads([]byte("\x1bOA"), now)
			} else {
				r.trackKeyReads([]byte("\x1b"+intro+"\x1bOA"), now)
			}
			next := now.Add(probeInputIdle)
			r.trackKeyReads([]byte("pwd"), next)
			for _, key := range []tea.KeyPressMsg{{Code: rune(intro[0]), Mod: tea.ModAlt}, {Code: tea.KeyUp}} {
				if r.keyTime(key) != now {
					t.Fatalf("lost key %s for %s, split=%v", key, intro, split)
				}
			}
			for _, c := range "pwd" {
				if r.keyTime(tea.KeyPressMsg{Code: c, Text: string(c)}) != next {
					t.Fatal("lost first byte of fresh edit")
				}
			}
			if len(r.keyReads) != 0 {
				t.Fatal("stale key timestamp")
			}
		}
	}
}

func TestHelpDraftRejectedTextIgnoresTerminalReports(t *testing.T) {
	for _, report := range []string{
		"\x1b]11;rgb:ffff/ffff/ffff\a", "\x1bP>|XTerm(388)\x1b\\", "\x1b_who\x1b\\",
	} {
		r := &helpDraftInput{}
		now := time.Now()
		r.lastRead = now
		r.trackKeyReads([]byte(report[:2]), now)
		d := &helpDraft{input: r, typed: true}
		d.recordEdit(now)
		d.invalid = true
		d.recordEdit(now)
		for _, b := range []byte(report[2:]) {
			r.trackKeyReads([]byte{b}, now)
		}
		for _, frame := range []string{decodedCursorReply, "\x1b[<64;1;1M", "\x1b[97;1:3u", pasteOpener, "pwd", pasteCloser} {
			r.trackKeyReads([]byte(frame), now)
		}
		if r.keyTime(tea.PasteMsg{Content: "pwd"}) != now || len(r.keyReads) != 0 {
			t.Fatalf("expected one paste and no keys from report %q or paste payload: %v", report, r.keyReads)
		}
		for _, frame := range []string{"\x1b", "é", "\x1bOA", "\x1bOR", "\x1b]"} {
			r.trackKeyReads([]byte(frame), now)
		}
		for _, key := range []tea.KeyPressMsg{{Code: 'é', Mod: tea.ModAlt}, {Code: tea.KeyUp}, {Code: tea.KeyF3}, {Code: ']', Mod: tea.ModAlt}} {
			if r.keyTime(key) != now {
				t.Fatalf("lost read time for %s", key)
			}
		}
		r.trackKeyReads([]byte("\ufffd"), now)
		for range len("\ufffd") {
			if r.keyTime(uv.UnknownEvent("")) != now {
				t.Fatal("lost invalid input")
			}
		}
		next := now.Add(probeInputIdle)
		r.trackKeyReads([]byte("éx"), next)
		for _, c := range "éx" {
			if r.keyTime(tea.KeyPressMsg{Code: c, Text: string(c)}) != next {
				t.Fatal("lost read time of printable key")
			}
		}
		if len(r.keyReads) != 0 {
			t.Fatal("stale key timestamp")
		}
	}
}

func TestHelpDraftRejectedEditKeepsOriginalTime(t *testing.T) {
	for _, gap := range []time.Duration{150 * time.Millisecond, 250 * time.Millisecond} {
		t.Run(gap.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newHelpPager("one\ntwo\nthree\n", 80, 2)
				d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
				m.draft = d
				if err := m.draw(); err != nil {
					t.Fatal(err)
				}
				keys := func(text string) {
					for _, r := range text {
						m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
					}
				}
				keys("echo")
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
				time.Sleep(125 * time.Millisecond)
				m.Update(tea.CursorPositionMsg{})
				if !d.invalid || !m.quitting {
					t.Fatal("replayed End must reject the original edit")
				}
				time.Sleep(gap - 125*time.Millisecond)
				keys("jq")
				if gap < probeInputIdle {
					if !d.invalid {
						t.Fatal("accepted a suffix of the rejected edit")
					}
				} else if d.invalid || string(d.text) != "jq" {
					t.Fatalf("lost separate edit: invalid=%v text=%q", d.invalid, d.text)
				}
			})
		})
	}
}

func TestHelpDraftWheelAndPendingKeys(t *testing.T) {
	const wheel = "\x1b[<64;1;1M"
	for i := 0; i <= len(wheel); i++ {
		r := &helpDraftInput{}
		read := draftPipe(t, r)
		r.beginProbe()
		for _, part := range []string{wheel[:i], wheel[i:]} {
			if part != "" {
				read(part)
			}
			if len(r.keyReads) != 0 {
				t.Fatalf("wheel split at %d extended typing", i)
			}
		}
		read(wheel + "x")
		if len(r.keyReads) != 1 || r.keyReads[0].textBytes != 1 {
			t.Fatalf("lost key after wheel split at %d", i)
		}
	}
}

func TestHelpDraftReplyAndSuffixInSameRead(t *testing.T) {
	for _, gap := range []time.Duration{50 * time.Millisecond, probeInputIdle} {
		synctest.Test(t, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			r := &helpDraftInput{output: io.Discard}
			d := &helpDraft{input: r, probeStart: time.Now()}
			m.draft = d
			read := draftPipe(t, r)
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: 'G', Text: "G"})
			time.Sleep(gap)
			if got := read(draftCursorReply + "IT"); got != decodedCursorReply+"IT" {
				t.Fatalf("read %q", got)
			}
			// Tea delivers both the reply and the suffix after a scheduling delay.
			time.Sleep(time.Second)
			m.Update(tea.CursorPositionMsg{})
			m.Update(draftProbeExpired{})
			for _, c := range "IT" {
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
			if gap < probeInputIdle {
				if !d.enabled || string(d.text) != "GIT" {
					t.Fatalf("split a single read into separate commands: %q", d.text)
				}
			} else if string(d.text) != "IT" {
				t.Fatalf("lost separate edit %q", d.text)
			}
		})
	}
}

func TestHelpDraftUnknownEditBeforeReply(t *testing.T) {
	for _, edit := range []tea.Msg{uv.UnknownEvent("x"), uv.UnknownCsiEvent("\x1b[99~"), uv.UnknownSs3Event("\x1bO?")} {
		m := newHelpPager("one\ntwo\nthree\n", 80, 2)
		d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
		m.draft = d
		if err := m.draw(); err != nil {
			t.Fatal(err)
		}
		m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
		m.Update(edit)
		m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
		m.Update(tea.CursorPositionMsg{})
		if !d.invalid {
			t.Fatalf("ignored %T inside a pending draft", edit)
		}
	}
}

func TestHelpDraftQuitKeyInsideCommand(t *testing.T) {
	for _, code := range []rune{tea.KeyEnd, tea.KeyEscape} {
		for _, reply := range []bool{true, false} {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: 'x', Text: "x"})
			m.Update(tea.KeyPressMsg{Code: code})
			m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
			if d.probeDone || m.quitting {
				t.Fatalf("key %d split an unconfirmed command", code)
			}
			if reply {
				m.Update(tea.CursorPositionMsg{})
			} else {
				d.probeInput = time.Now().Add(-probeInputIdle)
				m.Update(draftProbeExpired{})
			}
			if !m.quitting || d.invalid != reply || d.enabled != reply {
				t.Fatalf("key %d, reply=%v: quitting=%v invalid=%v enabled=%v", code, reply, m.quitting, d.invalid, d.enabled)
			}
			if !reply {
				for _, r := range "pwd" {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				if d.invalid || string(d.text) != "pwd" {
					t.Fatalf("discarded edit affected subsequent command: invalid=%v text=%q", d.invalid, d.text)
				}
			}
		}
	}
}

func TestHelpDraftShortcutAcrossReply(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		reply, tick         bool
	}{
		{"reply between keys", "g", "q", true, true},
		{"reply inside longer prefix", "g", "ggq", true, true},
		{"reply after quit", "gq", "", true, true},
		{"idle prefix then quit", "g", "", true, true},
		{"quit beats idle tick", "g", "", true, false},
		{"command beats tick after reply", "g", "q", true, false},
		{"command beats tick before reply", "gq", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			typeKeys := func(s string) {
				for _, r := range s {
					m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
			}
			typeKeys(tc.before)
			if tc.reply {
				m.Update(tea.CursorPositionMsg{})
			}
			typeKeys(tc.after)
			m.Update(draftProbeExpired{})
			if m.quitting || d.probeDone {
				t.Fatal("decided before the typing window ended")
			}
			d.probeInput = time.Now().Add(-probeInputIdle)
			if tc.tick {
				m.Update(draftProbeExpired{})
				if m.quitting != (tc.before+tc.after != "g") || len(d.text) != 0 {
					t.Fatalf("shortcut left draft %q, quitting=%v", d.text, m.quitting)
				}
			}
			if tc.before+tc.after == "g" {
				typeKeys("q")
				d.probeInput = time.Now().Add(-probeInputIdle)
			}
			typeKeys("git status")
			if !tc.reply {
				m.Update(tea.CursorPositionMsg{})
			}
			if !m.quitting || d.enabled || d.invalid || string(d.text) != "git status" {
				t.Fatalf("quitting=%v enabled=%v invalid=%v text=%q", m.quitting, d.enabled, d.invalid, d.text)
			}
		})
	}
}

func TestHelpDraftSpaceScrollsBeforeIdle(t *testing.T) {
	m := newHelpPager(strings.Repeat("line\n", 32), 80, 3)
	m.draft = &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
	if err := m.draw(); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		before := m.viewport.YOffset()
		m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		if m.viewport.YOffset() <= before || len(m.draft.early) > 0 {
			t.Fatal("Space held until the next idle tick")
		}
	}
}

func TestHelpDraftDeferredUpAtBottom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newHelpPager("one\ntwo\nthree\n", 80, 3)
		r := &helpDraftInput{output: io.Discard}
		m.draft = &helpDraft{input: r, probeStart: time.Now()}
		if err := m.draw(); err != nil {
			t.Fatal(err)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
		if !m.quitting || r.waiting {
			t.Fatal("expected to reach the bottom with navigation still pending")
		}
		time.Sleep(25 * time.Millisecond)
		r.escapeStarted = time.Now()
		r.forwardByte(nil, '\x1b')
		time.Sleep(120 * time.Millisecond)
		r.probeEscape = escapeSeparate
		r.forwardByte(nil, 'O')
		r.forwardByte(nil, 'A')
		r.lastRead = time.Now()
		time.Sleep(55 * time.Millisecond)
		m.Update(navigationIdle{})
		if r.waiting || m.draft.burstRemaining() != 145*time.Millisecond {
			t.Fatal("expected to wait only for the rest of the key lookahead")
		}
		time.Sleep(145 * time.Millisecond)
		m.Update(navigationIdle{})
		if !r.waiting || r.partialInput() || m.draft.typed || m.draft.invalid {
			t.Fatal("deferred Up blocked handoff or changed the next edit")
		}
	})
}

func TestHelpDraftNavigationAfterPrintablePrefix(t *testing.T) {
	for _, tc := range []struct {
		name             string
		move             tea.Msg
		replyFirst, tick bool
	}{
		{"Down then reply and tick", tea.KeyPressMsg{Code: tea.KeyDown}, false, true},
		{"Down then reply and quit", tea.KeyPressMsg{Code: tea.KeyDown}, false, false},
		{"reply then Down", tea.KeyPressMsg{Code: tea.KeyDown}, true, false},
		{"reply then page down", tea.KeyPressMsg{Code: tea.KeyPgDown}, true, true},
		{"Space then reply and tick", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, false, true},
		{"Space then reply and quit", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, false, false},
		{"reply then Space", tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}, true, true},
		{"wheel then reply", tea.MouseWheelMsg{Button: tea.MouseWheelDown}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\nfour\nfive\nsix\nseven\neight\n", 80, 3)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now()}
			m.draft = d
			if err := m.draw(); err != nil {
				t.Fatal(err)
			}
			m.Update(tea.KeyPressMsg{Code: 'g', Text: "g"})
			if tc.replyFirst {
				m.Update(tea.CursorPositionMsg{})
			}
			m.Update(tc.move)
			if !tc.replyFirst {
				m.Update(tea.CursorPositionMsg{})
			}
			d.probeInput = time.Now().Add(-probeInputIdle)
			if tc.tick {
				m.Update(draftProbeExpired{})
			}
			if m.quitting || d.enabled || tc.tick && m.viewport.YOffset() == 0 {
				t.Fatal("navigation did not scroll the open pager")
			}
			m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
			d.probeInput = time.Now().Add(-probeInputIdle)
			m.Update(navigationIdle{})
			if !m.quitting || d.enabled || d.invalid || len(d.text) != 0 {
				t.Fatalf("quitting=%v invalid=%v text=%q", m.quitting, d.invalid, d.text)
			}
		})
	}
}

func TestHelpDraftNavigationStillExpiresEscape(t *testing.T) {
	m := newHelpPager("one\ntwo\nthree\n", 80, 2)
	d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now().Add(-3 * time.Second)}
	m.draft = d
	if err := m.draw(); err != nil {
		t.Fatal(err)
	}
	if _, cmd := m.Update(draftProbeExpired{}); !d.probeDone || cmd == nil {
		t.Fatal("expected navigation to keep watching the outstanding query")
	}
	d.input.cursorQueries = 0
	if _, cmd := m.Update(draftProbeExpired{}); cmd == nil {
		t.Fatal("navigation stopped watching for Escape after the last reply")
	}
	d.input.cursorMatched = 1
	d.input.lastRead = time.Now().Add(-time.Second)
	m.Update(draftProbeExpired{})
	if !m.quitting || d.input.probeEscape != escapeDelivered {
		t.Fatal("lost Escape during navigation")
	}
}

func TestHelpDraftProbeWaitsForSlowTerminal(t *testing.T) {
	for _, tc := range []struct {
		name           string
		age, inputIdle time.Duration
		wait           bool
	}{
		{"idle", 350 * time.Millisecond, 0, true},
		{"typing", 350 * time.Millisecond, time.Millisecond, true},
		{"silent terminal after typing", time.Second, 350 * time.Millisecond, false},
		{"silent terminal while idle", 3 * time.Second, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newHelpPager("one\ntwo\nthree\n", 80, 2)
			d := &helpDraft{input: &helpDraftInput{output: io.Discard}, probeStart: time.Now().Add(-tc.age)}
			m.draft = d
			d.input.beginProbe()
			if tc.inputIdle != 0 {
				m.Update(tea.KeyPressMsg{Text: "x", Code: 'x'})
				d.probeInput = time.Now().Add(-tc.inputIdle)
			}
			_, cmd := m.negotiateDraft(draftProbeExpired{})
			if d.probeDone == tc.wait || tc.wait && cmd == nil {
				t.Fatalf("probeDone=%v, want wait=%v", d.probeDone, tc.wait)
			}
			if tc.wait {
				m.Update(tea.CursorPositionMsg{})
				if !d.enabled || !d.probeDone {
					t.Fatal("late cursor reply did not enable drafts")
				}
			}
		})
	}
}

func TestHelpDraftConditionalAfterIdleEscape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &helpDraftInput{enabled: true, waiting: true, cursorQueries: 1}
		at := time.Now()
		r.frame([]byte("\x1b"))
		time.Sleep(270 * time.Millisecond)
		const command = "[[ -d .git ]]"
		got := string(r.frame([]byte(command)))
		r.trackKeyReads([]byte(got), time.Now())
		if got != encodedEscape+command || r.keyTime(tea.KeyPressMsg{Code: tea.KeyEscape}) != at {
			t.Fatalf("lost Escape or changed conditional: %q", got)
		}
	})
}

func TestHelpDraftAdmittedEscapeTiming(t *testing.T) {
	for _, tc := range []struct {
		next, want string
		delayed    bool
	}{
		{"j", "\x1bj", false},
		{"j", encodedEscape + "j", true},
		{"[[A", "\x1b[[A", true}, // Linux console F1
		{"[1;1R", decodedCursorReply, true},
		{"[B", "\x1b[B", true},
		{"[<64;1;1M", "\x1b[<64;1;1M", true},
		{"[3~", "\x1b[3~", true},
		{"OA", "\x1bOA", true},
		{"OR", "\x1bOR", true},
		{"[1;2R", "\x1b[1;2R", true},     // Shift+F3 and position
		{"[1;2:3D", "\x1b[1;2:3D", true}, // key release
		{"[3$", "\x1b[3$", true},         // URxvt Shift+Delete
		{"[?1;2$y", "\x1b[?1;2$y", true}, // mode report
		{"[I", "\x1b[I", true},           // focus
		{"[99~", "\x1b[99~", true},       // unknown editing key
		{"O?", "\x1bO?", true},
		{"[200~text" + pasteCloser, pasteOpener + pasteCloser, true},
		{"[1;" + pasteOpener + "x" + pasteCloser + "y", encodedEscape + "[1;" + pasteOpener + pasteCloser + "y", true},
	} {
		synctest.Test(t, func(t *testing.T) {
			// With text in the editor, SS3 is an editing key even
			// after the idle boundary. Only navigation defers it.
			r := &helpDraftInput{enabled: true, waiting: true, editing: true, cursorQueries: 1}
			at := time.Now()
			if len(r.frame([]byte{0x1b})) != 0 {
				t.Fatal("premature Escape")
			}
			if tc.delayed {
				time.Sleep(270 * time.Millisecond)
			}
			if got := string(r.frame([]byte(tc.next))); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if strings.HasPrefix(tc.want, encodedEscape) {
				r.trackKeyReads([]byte(tc.want), time.Now())
				if r.keyTime(tea.KeyPressMsg{Code: tea.KeyEscape}) != at {
					t.Fatal("lost original Escape time")
				}
			} else if len(r.heldEscapeAt) != 0 {
				t.Fatal("spurious Escape")
			}
		})
	}
}

func TestHelpDraftCanceledAdmittedReport(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := &helpDraftInput{enabled: true, waiting: true, cursorQueries: 1}
		r.frame([]byte{0x1b})
		time.Sleep(100 * time.Millisecond)
		r.frame([]byte("[1;"))
		if tag := r.recoveryTag(); tag != "r4" {
			t.Fatalf("wrong cancellation marker %q", tag)
		}
	})
}

func TestHelpDraftPartialReplyAfterQuit(t *testing.T) {
	input := &helpDraftInput{probing: true, waiting: true, cursorQueries: 1, cursorMatched: 4, probeEscape: escapeSeparate}
	if tag := input.recoveryTag(); tag != "r4" {
		t.Fatalf("treated an incomplete report as a committed Escape: %q", tag)
	}
}

func TestHelpDraftSplitMouseWithoutQuery(t *testing.T) {
	const wheel = "\x1b[<64;55;9M"
	for split := 2; split < len(wheel); split++ {
		r := &helpDraftInput{enabled: true}
		if len(r.frame([]byte(wheel[:split]))) != 0 || string(r.frame([]byte(wheel[split:]))) != wheel {
			t.Fatalf("did not reassemble wheel split at byte %d", split)
		}
	}
}

// The terminal and user share the same input stream. The raw paste can contain
// control-like text, and either paste delimiter can be split by the transport.
func TestHelpDraftFramesFragmentedPaste(t *testing.T) {
	reply := draftCursorReply
	paste := "first\nsecond 👩‍💻" + reply
	for split := 1; split < len(pasteOpener); split++ {
		input := &helpDraftInput{waiting: true, cursorQueries: 1}
		var output []byte
		for _, fragment := range []string{pasteOpener[:split], pasteOpener[split:] + paste, pasteCloser[:split], pasteCloser[split:]} {
			output = append(output, input.frame([]byte(fragment))...)
			if input.replied {
				t.Fatal("accepted a status report from inside a paste")
			}
		}
		if string(output) != pasteOpener+pasteCloser || input.takePaste("") != paste {
			t.Fatal("changed paste content or its boundaries")
		}
		output = input.frame([]byte(reply))
		if !input.replied || !bytes.Equal(output, []byte(decodedCursorReply)) {
			t.Fatal("missed the terminal status reply")
		}
	}
}

func TestHelpDraftRejectsInvalidPasteAsAWhole(t *testing.T) {
	d := &helpDraft{typed: true, input: &helpDraftInput{}}
	d.appendText("echo ")
	d.input.frame([]byte(pasteOpener + "a" + "\x1b[0n" + "b" + pasteCloser))
	d.appendText(d.textFor(tea.PasteMsg{Content: "ab"}))
	if !d.invalid {
		t.Fatal("staged a command after its control bytes were removed")
	}
}

func TestHelpDraftKeepsLiteralPaste(t *testing.T) {
	const text = "café 👩‍💻 �\nsecond line"
	d := &helpDraft{typed: true, input: &helpDraftInput{}}
	d.input.frame([]byte(pasteOpener + text + pasteCloser))
	d.appendText(d.textFor(tea.PasteMsg{}))
	if d.invalid || string(d.text) != text {
		t.Fatalf("original Unicode and line endings must survive: %q", d.text)
	}
}

func TestHelpDraftWaitsForCompleteUnicode(t *testing.T) {
	const text = "é猫💻"
	input := &helpDraftInput{}
	var got []byte
	for _, b := range []byte(text) {
		chunk := input.completeUTF8([]byte{b})
		if len(chunk) > 0 && !utf8.Valid(chunk) {
			t.Fatalf("returned an incomplete character: %x", chunk)
		}
		got = append(got, chunk...)
	}
	if string(got) != text {
		t.Fatalf("got %q, want %q", got, text)
	}
}

func TestHelpDraftLeavesPostReplyBytesForShell(t *testing.T) {
	ttyInput, terminalWriter, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ttyInput.Close()
	defer terminalWriter.Close()
	var queries bytes.Buffer
	input := &helpDraftInput{File: ttyInput, output: &queries, enabled: true}
	for i := 0; i < 2; i++ {
		if err := input.requestReply(); err != nil {
			t.Fatal(err)
		}
	}
	const consumed = "é" + draftCursorReply + "git" + draftCursorReply
	const suffix = " status"
	if _, err := io.WriteString(terminalWriter, consumed+suffix); err != nil {
		t.Fatal(err)
	}
	if err := terminalWriter.Close(); err != nil {
		t.Fatal(err)
	}
	var got bytes.Buffer
	var buf [1]byte
	for {
		n, err := input.Read(buf[:])
		got.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	const decoded = "é" + decodedCursorReply + "git" + decodedCursorReply
	if got.String() != decoded {
		t.Fatalf("pager decoded %q, want %q", got.String(), decoded)
	}
	left, err := io.ReadAll(ttyInput)
	if err != nil || string(left) != suffix {
		t.Fatalf("shell read %q, want %q (error %v)", left, suffix, err)
	}
}
