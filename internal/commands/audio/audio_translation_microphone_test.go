package audio

import (
	"bytes"
	"context"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestTranslationMicrophoneMuteKeepsSessionAndDropsBufferedSpeech(t *testing.T) {
	ctx := terminalTranslationTestContext(t)
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	frames := make(chan []byte, 20)
	session.append = func(ctx context.Context, data []byte) error {
		select {
		case frames <- bytes.Clone(data):
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	opens := 0
	firstClosed := make(chan struct{})
	options.Capture = func(ctx context.Context, _ string, send func([]byte) error) error {
		opens++
		if err := send([]byte{byte(opens), 0}); err != nil {
			return err
		}
		<-ctx.Done()
		err := send([]byte{byte(opens), 1})
		if opens == 1 {
			close(firstClosed)
		}
		return err
	}
	m := &terminalTranslationModel{ctx: ctx, width: 40, height: 16, options: options, validateCapture: func(string) error { return nil }}
	m.focusSetupAction()
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)
	defer func() {
		m.cancelRun()
		m.workers.Wait()
		require.NoError(t, m.result.Close())
	}()
	nextFrame := func() []byte {
		t.Helper()
		select {
		case data := <-frames:
			return data
		case <-ctx.Done():
			t.Fatal("timed out waiting for capture")
			return nil
		}
	}
	require.Equal(t, []byte{1, 0}, nextFrame())
	for m.state.State != "listening" {
		m.Update(m.waitForTranslationUpdate()())
	}
	m.Update(tea.KeyPressMsg{Code: 'm', Mod: tea.ModShift})
	require.Contains(t, m.View().Content, "Muted")
	require.Contains(t, m.View().Content, "M unmute")
	require.NotContains(t, m.View().Content, "Speak now")
	select {
	case <-firstClosed:
	case <-ctx.Done():
		t.Fatal("mute did not release the microphone")
	}
	silence := make([]byte, 4800)
	require.Equal(t, silence, nextFrame())
	m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	for {
		frame := nextFrame()
		if !bytes.Equal(frame, silence) {
			require.Equal(t, []byte{2, 0}, frame)
			break
		}
	}
	require.Contains(t, m.View().Content, "M mute")
	m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	require.Equal(t, []byte{2, 1}, nextFrame(), "normal stop keeps the last complete samples")
	select {
	case <-m.done:
	case <-time.After(2 * time.Second):
		t.Fatal("translation did not finish")
	}
	require.NoError(t, m.result.Err)
	require.True(t, m.result.Complete)
}
