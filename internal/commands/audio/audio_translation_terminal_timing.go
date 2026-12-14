package audio

import (
	"fmt"
	"io"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

const translationSignalThresholdPCM16 = 512

// The capture worker owns the input signal timing. The receiver records the
// translated caption and closes the input window. Read the report after joins.
type terminalTranslationTiming struct {
	start, setupEnd, captureStart, firstCaptureFrame        time.Time
	captureEnd, firstPlayerRead, playerEnded, stopRequested time.Time
	originalReady, translationReady                         time.Time
	rate, channels                                          int
	playerSignalRead, playerSignalClock                     time.Time
	setupSucceeded                                          bool
	inputSignalFrame, inputWriteStart, inputWriteComplete   time.Time
	inputSignalOffset, outputSignalOffset                   time.Duration
	original, translated, firstPCM, firstSignal             terminalTranslationTimingEvent
	input                                                   terminalTranslationInputTiming
}

type terminalTranslationInputTiming struct {
	mu                       sync.Mutex
	until, lastFrame         time.Time
	chunks                   int
	longestGap, longestWrite terminalTranslationTimingSpan
}

type terminalTranslationTimingSpan struct {
	start      time.Time
	duration   time.Duration
	inProgress bool
}

func (s *terminalTranslationTimingSpan) record(start, end time.Time, inProgress bool) {
	duration := end.Sub(start)
	if duration >= 0 && (s.start.IsZero() || duration > s.duration) {
		*s = terminalTranslationTimingSpan{start: start, duration: duration, inProgress: inProgress}
	}
}

func (t *terminalTranslationInputTiming) recordFrame(at time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.until.IsZero() && !at.Before(t.until) {
		return
	}
	if !t.lastFrame.IsZero() {
		t.longestGap.record(t.lastFrame, at, false)
	}
	t.lastFrame = at
	t.chunks++
}

func (t *terminalTranslationInputTiming) recordWrite(start, end time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	inProgress := !t.until.IsZero() && end.After(t.until)
	if inProgress {
		end = t.until
	}
	t.longestWrite.record(start, end, inProgress)
}

func (t *terminalTranslationInputTiming) stop() time.Time {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := time.Now()
	if t.until.IsZero() {
		t.until = at
	}
	return at
}

type terminalTranslationTimingEvent struct {
	at          time.Time
	alignmentMS *float64
}

func terminalTranslationTimedEvent(item terminalTranslationReceived) terminalTranslationTimingEvent {
	event := terminalTranslationTimingEvent{at: item.receivedAt}
	if ms := item.event.ElapsedMS; ms != nil && *ms >= 0 && !math.IsInf(*ms, 0) {
		value := *ms
		event.alignmentMS = &value
	}
	return event
}

func (t *terminalTranslationTiming) lines() []string {
	if t == nil {
		return nil
	}
	lines := []string{
		"Live translation timing",
		"Local times start at session launch.",
		fmt.Sprintf("Signal threshold %d PCM16. PCM receipt excludes speaker playback.", translationSignalThresholdPCM16),
	}
	stage := func(label string, at time.Time) {
		if !at.IsZero() {
			lines = append(lines, fmt.Sprintf("%-31s %d ms", label, at.Sub(t.start).Milliseconds()))
		}
	}
	event := func(label string, entry terminalTranslationTimingEvent) {
		if entry.at.IsZero() {
			return
		}
		line := fmt.Sprintf("%-31s %d ms", label, entry.at.Sub(t.start).Milliseconds())
		if !t.inputSignalFrame.IsZero() {
			line += fmt.Sprintf("  from input frame %+d ms", entry.at.Sub(t.inputSignalFrame).Milliseconds())
		}
		if entry.alignmentMS != nil {
			line += fmt.Sprintf("  alignment %g ms", *entry.alignmentMS)
		}
		lines = append(lines, line)
	}
	if t.setupSucceeded {
		stage("Session ready", t.setupEnd)
	} else {
		stage("Setup ended", t.setupEnd)
	}
	stage("Capture started", t.captureStart)
	stage("First capture frame ready", t.firstCaptureFrame)
	stage("Capture ended", t.captureEnd)
	if !t.stopRequested.IsZero() && !t.captureEnd.Before(t.stopRequested) {
		lines = append(lines, fmt.Sprintf("Stop to capture exit            %d ms", t.captureEnd.Sub(t.stopRequested).Milliseconds()))
	}
	stage("Input signal frame ready", t.inputSignalFrame)
	stage("Input signal write started", t.inputWriteStart)
	stage("Input signal write completed", t.inputWriteComplete)
	if t.input.chunks > 0 {
		window := "before first translated caption"
		if t.input.until.IsZero() {
			window = "through capture end"
		}
		lines = append(lines, fmt.Sprintf("Input chunks %s: %d", window, t.input.chunks))
		stage("Last input chunk ready", t.input.lastFrame)
		span := func(label string, interval terminalTranslationTimingSpan) {
			if !interval.start.IsZero() {
				line := fmt.Sprintf("%-31s %d ms  at %d ms", label, interval.duration.Milliseconds(), interval.start.Sub(t.start).Milliseconds())
				if interval.inProgress {
					line += "  in progress at first translated caption"
				}
				lines = append(lines, line)
			}
		}
		span("Longest input chunk interval", t.input.longestGap)
		span("Longest input write", t.input.longestWrite)
		if !t.input.until.IsZero() && t.input.until.Before(t.captureEnd) {
			lines = append(lines, fmt.Sprintf("%-31s %d ms  capture active", "Last chunk to translated caption", t.input.until.Sub(t.input.lastFrame).Milliseconds()))
		}
	}
	if !t.inputSignalFrame.IsZero() {
		lines = append(lines, fmt.Sprintf("%-31s %d ms", "Signal offset in input PCM", t.inputSignalOffset.Milliseconds()))
	} else if !t.firstCaptureFrame.IsZero() {
		lines = append(lines, "Captured audio stayed below the signal threshold.")
	}
	event("First original caption received", t.original)
	event("First translated caption received", t.translated)
	stage("Original caption ready to render", t.originalReady)
	stage("Translation ready to render", t.translationReady)
	if !t.original.at.IsZero() && !t.translated.at.IsZero() {
		lines = append(lines, "The first captions can refer to different speech.")
	}
	event("First translated PCM received", t.firstPCM)
	event("First translated signal received", t.firstSignal)
	if t.channels > 0 {
		lines = append(lines, fmt.Sprintf("Translated audio                %d Hz, channels %d", t.rate, t.channels))
	}
	stage("First PCM read by player", t.firstPlayerRead)
	stage("First signal read by player", t.playerSignalRead)
	stage("Player clock reached signal", t.playerSignalClock)
	stage("Stop pressed", t.stopRequested)
	if !t.stopRequested.IsZero() && !t.playerEnded.Before(t.stopRequested) {
		lines = append(lines, fmt.Sprintf("Stop to player exit             %d ms", t.playerEnded.Sub(t.stopRequested).Milliseconds()))
	}
	if !t.firstSignal.at.IsZero() {
		lines = append(lines, fmt.Sprintf("%-31s %d ms", "Signal offset in translated PCM", t.outputSignalOffset.Milliseconds()))
	} else if !t.firstPCM.at.IsZero() {
		lines = append(lines, "Translated PCM stayed below the signal threshold.")
	}
	return lines
}

// Scan the first sample that crosses the threshold. Keep alignment when the
// decoder splits a PCM16 sample across writes.
type terminalTranslationSignalMarker struct {
	bytes int64
	low   byte
	found bool
}

func (m *terminalTranslationSignalMarker) scan(data []byte) {
	if m.found {
		return
	}
	for _, b := range data {
		if m.bytes%2 == 0 {
			m.low = b
		} else {
			sample := int16(uint16(m.low) | uint16(b)<<8)
			if sample >= translationSignalThresholdPCM16 || sample <= -translationSignalThresholdPCM16 {
				m.bytes-- // Point to the beginning of the sample.
				m.found = true
				return
			}
		}
		m.bytes++
	}
}

// Read timestamps the first PCM bytes handed to the playback helper.
// Physical output latency also includes the helper and audio device buffers.
type timedTranslationPlayerInput struct {
	io.ReadCloser
	timing         *terminalTranslationTiming
	rate, channels int
	marker         terminalTranslationSignalMarker
	// The pipe writer and FFplay status reader run concurrently. Zero means
	// no signal yet. Store the end of the first frame containing a signal.
	signalFrame atomic.Int64
}

func (input *timedTranslationPlayerInput) Read(data []byte) (int, error) {
	n, err := input.ReadCloser.Read(data)
	if n > 0 && !input.marker.found {
		now := time.Now()
		if input.timing.firstPlayerRead.IsZero() {
			input.timing.firstPlayerRead = now
		}
		input.marker.scan(data[:n])
		if input.marker.found {
			input.timing.playerSignalRead = now
			input.signalFrame.Store(input.marker.bytes/int64(2*input.channels) + 1)
		}
	}
	return n, err
}

// Use the actual stream offset. The player can skip silence and add padding.
func (input *timedTranslationPlayerInput) progress(position time.Duration) {
	frame := input.signalFrame.Load()
	if frame > 0 && input.timing.playerSignalClock.IsZero() && position >= terminalTranslationDuration(frame*2, input.rate, 1) {
		input.timing.playerSignalClock = time.Now()
	}
}
