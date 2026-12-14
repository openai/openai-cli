package audio

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"os"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/audiomedia"
)

type translationSpeakerCheck struct {
	cancel context.CancelFunc
	done   <-chan error
	note   string
}

func (m *terminalTranslationModel) stopSpeakerCheck() {
	if m.speakerCheck != nil {
		m.speakerCheck.cancel()
		m.speakerCheck = nil
	}
}

func (m *terminalTranslationModel) testSpeakers() tea.Cmd {
	if m.speakerCheck != nil && m.speakerCheck.done != nil {
		return nil
	}
	m.requestOutputName()
	const rate = 24000
	// Use the same mono PCM player as translated speech. Fade both edges to avoid clicks.
	samples := rate / 2
	pcm := make([]byte, samples*2)
	for i := range samples {
		gain := float64(min(i, samples-1-i, rate/100)) / (rate / 100)
		tone := math.Sin(2 * math.Pi * 440 * float64(i) / rate)
		binary.LittleEndian.PutUint16(pcm[2*i:], uint16(int16(4000*gain*tone)))
	}
	ctx, cancel := context.WithCancel(m.ctx)
	done := make(chan error, 1)
	m.speakerCheck = &translationSpeakerCheck{cancel: cancel, done: done, note: "Playing a test tone…"}
	play := m.options.Play
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		done <- play(ctx, io.NopCloser(bytes.NewReader(pcm)), rate, 1, nil)
	}()
	return terminalTranslationPoll()
}

type translationPlaybackGap struct{ start, end int64 }

// Playback reads bytes already written to the session's private recording.
// Only the session owns the file. One player reads at a time.
type terminalTranslationPCMReader struct {
	file           *os.File
	mu             sync.Mutex
	ready          *sync.Cond
	offset, end    int64
	gaps           []translationPlaybackGap
	ended, closed  bool
	readEOF        bool
	rate, channels int
	queuedUntil    time.Time
	flushedAt      int64 // Recording offset of the most recent silent tail.
	padding        int64 // Playback-only bytes remaining in that tail.
}

func newTerminalTranslationPCMReader(file *os.File, rate, channels int) *terminalTranslationPCMReader {
	p := &terminalTranslationPCMReader{file: file, rate: rate, channels: channels}
	p.ready = sync.NewCond(&p.mu)
	return p
}

func (p *terminalTranslationPCMReader) publishRange(start, end int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.publishLocked(start, end)
}

// Keep the open device supplied during a real pause. A burst of old silence
// must never queue behind unread speech or delay the next word.
func (p *terminalTranslationPCMReader) publishQuiet(start, end int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offset != p.end || p.padding != 0 || time.Until(p.queuedUntil) > 40*time.Millisecond {
		return
	}
	frame := int64(2 * p.channels)
	p.publishLocked(start, min(end, start+frame*int64(p.rate/10)))
	// This packet is already silent. It needs no additional device tail.
	p.flushedAt = p.end
}

func (p *terminalTranslationPCMReader) publishLocked(start, end int64) {
	if end <= p.end || end <= start || p.closed {
		return
	}
	// Preserve unread words when the service gets ahead of the player.
	// Gaps affect only live playback, never the recording.
	if start > p.end {
		p.gaps = append(p.gaps, translationPlaybackGap{p.end, start})
	}
	p.end = end
	p.ready.Signal()
}

func (p *terminalTranslationPCMReader) Read(data []byte) (int, error) {
	if len(data) == 0 {
		return 0, nil
	}
	p.mu.Lock()
	for p.offset == p.end && !p.closed && p.padding == 0 {
		// FFplay holds the last partial packet during a gap. Flush it once,
		// after queued sound and a small allowance for network jitter.
		if p.offset > p.flushedAt && p.offset%int64(2*p.channels) == 0 {
			delay := time.Until(p.queuedUntil.Add(60 * time.Millisecond))
			if p.ended || delay <= 0 {
				p.flushedAt = p.offset
				p.padding = audiomedia.PCMPlaybackTailFrames(p.rate, p.channels) * int64(2*p.channels)
				p.queueFrames(p.padding / int64(2*p.channels))
				break
			}
			timer := time.AfterFunc(delay, p.wakeReader)
			p.ready.Wait()
			timer.Stop()
		} else if p.ended {
			break
		} else {
			p.ready.Wait()
		}
	}
	if !p.closed && p.padding > 0 {
		n := min(int64(len(data)), p.padding)
		clear(data[:n])
		p.padding -= n
		p.mu.Unlock()
		return int(n), nil
	}
	if p.closed || p.offset == p.end {
		if !p.closed {
			p.readEOF = true
		}
		p.mu.Unlock()
		return 0, io.EOF
	}
	if len(p.gaps) > 0 && p.offset == p.gaps[0].start {
		p.offset = p.gaps[0].end
		p.gaps = p.gaps[1:]
	}
	end := p.end
	if len(p.gaps) > 0 {
		end = p.gaps[0].start
	}
	offset := p.offset
	data = data[:min(int64(len(data)), end-offset)]
	p.offset += int64(len(data))
	// Count complete frames even when the caller reads one byte at a time.
	alignment := int64(2 * p.channels)
	p.queueFrames(p.offset/alignment - offset/alignment)
	p.mu.Unlock()

	// ReadAt leaves the recorder's write offset alone. Release the lock first
	// so playback never makes the session wait to publish more data.
	n, err := p.file.ReadAt(data, offset)
	if err == io.EOF && n < len(data) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (p *terminalTranslationPCMReader) queueFrames(frames int64) {
	if now := time.Now(); p.queuedUntil.Before(now) {
		p.queuedUntil = now
	}
	p.queuedUntil = p.queuedUntil.Add(terminalTranslationDuration(frames*2, p.rate, 1))
}

func (p *terminalTranslationPCMReader) wakeReader() {
	p.mu.Lock()
	p.ready.Signal()
	p.mu.Unlock()
}

// finish wakes the reader and estimates when the queued samples will finish playing.
func (p *terminalTranslationPCMReader) finish() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ended = true
	p.ready.Broadcast()
	end := time.Now()
	if p.queuedUntil.After(end) {
		end = p.queuedUntil
	}
	remaining := p.end - p.offset
	for _, gap := range p.gaps {
		remaining -= gap.end - gap.start
	}
	end = end.Add(terminalTranslationDuration(remaining, p.rate, p.channels))
	if p.flushedAt < p.end {
		end = end.Add(terminalTranslationDuration(audiomedia.PCMPlaybackTailFrames(p.rate, p.channels)*2, p.rate, 1))
	}
	return end
}

func (p *terminalTranslationPCMReader) drained() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.readEOF
}

func (p *terminalTranslationPCMReader) Close() error {
	p.mu.Lock()
	p.closed = true
	p.ready.Broadcast()
	p.mu.Unlock()
	return nil
}

func (r *terminalTranslationResult) duration() time.Duration {
	return terminalTranslationDuration(r.AudioBytes, r.SampleRate, r.Channels)
}

func terminalTranslationDuration(audioBytes int64, sampleRate, channels int) time.Duration {
	if audioBytes <= 0 || channels <= 0 || sampleRate <= 0 {
		return 0
	}
	frames := audioBytes / int64(channels) / 2
	rate := int64(sampleRate)
	seconds, remainder := frames/rate, frames%rate
	if seconds >= math.MaxInt64/int64(time.Second) {
		return time.Duration(math.MaxInt64)
	}
	return time.Duration(seconds)*time.Second + time.Duration(remainder)*time.Second/time.Duration(rate)
}

func (r *terminalTranslationResult) playFrom(ctx context.Context, offset time.Duration, report func(time.Duration)) error {
	if r.stage == nil || r.AudioBytes <= 0 {
		return audioFailure("There is no translated audio to play.", nil)
	}
	audio, err := r.stage.reader("translation.pcm")
	if err != nil {
		return err
	}
	return audiomedia.PlayPCMFrom(ctx, audio, r.SampleRate, r.Channels, offset, report)
}

const translationReplayPrompt = "Press Space to hear the full translation."

func (m *terminalTranslationModel) replayOffset() time.Duration {
	if m.seekPosition == 0 && !m.seekToStart && m.result.ReplayStart < m.result.duration() {
		return m.result.ReplayStart
	}
	return m.seekPosition
}

func (m *terminalTranslationModel) toggleTranslationPlayback() tea.Cmd {
	if m.note == translationReplayPrompt {
		m.note = ""
	}
	if m.replayDone != nil {
		m.cancelReplay()
		return nil
	}
	m.requestOutputName()
	if m.replayErr != nil && errors.Is(m.lastErr, m.replayErr) {
		m.lastErr, m.note = m.result.Err, ""
		if m.lastErr != nil {
			m.note = m.lastErr.Error()
		}
	}
	if m.seekPosition == m.result.duration() {
		m.seekPosition, m.seekToStart = 0, false
	}
	ctx, cancel := context.WithCancel(m.ctx)
	done := make(chan struct{})
	m.cancelReplay, m.replayDone = cancel, done
	offset := m.replayOffset()
	m.replayPosition.Store(int64(offset))
	return m.runTranslationReplay(done, func() error {
		return m.result.playFrom(ctx, offset, func(position time.Duration) { m.replayPosition.Store(int64(position)) })
	})
}

func (m *terminalTranslationModel) runTranslationReplay(done chan struct{}, play func() error) tea.Cmd {
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer close(done)
		m.replayErr = play()
	}()
	return terminalTranslationPoll()
}

func translationReplayNotice(err error) string {
	switch {
	case errors.Is(err, audiomedia.ErrPlayerUnavailable):
		return "Install FFmpeg with FFplay to play this recording."
	case errors.Is(err, audiomedia.ErrPlaybackFailed):
		return "Playback failed. Check your audio output and try again."
	default:
		return "Could not read this recording for playback."
	}
}
