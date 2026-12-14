package audio

import (
	"context"
	"errors"
	"sync"
	"time"
)

var errTranslationMicrophoneMuted = errors.New("translation microphone muted")

type translationMicrophoneCapture struct {
	capture func(context.Context, string, func([]byte) error) error
	mu      sync.Mutex
	cancel  context.CancelCauseFunc
	resume  chan struct{}
}

func (m *translationMicrophoneCapture) muted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resume != nil
}

func (m *translationMicrophoneCapture) toggle() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.resume != nil {
		close(m.resume)
		m.resume = nil
		return
	}
	m.resume = make(chan struct{})
	if m.cancel != nil {
		m.cancel(errTranslationMicrophoneMuted)
	}
}

// Release the device during mute. Send silence on the existing session's media
// clock so pending captions and translated playback can continue.
func (m *translationMicrophoneCapture) run(ctx context.Context, device string, send func([]byte) error) error {
	const interval = 100 * time.Millisecond
	silence := make([]byte, 24000*2/10)
	for ctx.Err() == nil {
		m.mu.Lock()
		if resume := m.resume; resume != nil {
			m.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-resume:
			case <-time.After(interval):
				if err := send(silence); err != nil {
					return err
				}
			}
			continue
		}
		input, cancel := context.WithCancelCause(ctx)
		m.cancel = cancel
		m.mu.Unlock()
		err := m.capture(input, device, func(frame []byte) error {
			// A muted capture can drain buffered speech after closing the device.
			// A normal Stop must still flush its last samples.
			if errors.Is(context.Cause(input), errTranslationMicrophoneMuted) {
				return nil
			}
			return send(frame)
		})
		m.mu.Lock()
		m.cancel = nil
		muted := errors.Is(context.Cause(input), errTranslationMicrophoneMuted)
		cancel(nil)
		m.mu.Unlock()
		if !muted {
			return err
		}
	}
	return ctx.Err()
}
