package audio

import (
	"context"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/stretchr/testify/require"
)

func TestTerminalTranslationMeasuresCaptureAndReceivedEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := newTerminalTranslationSessionFixture()
		options := terminalTranslationFixtureOptions(session)
		options.MeasureTiming = true
		options.Listen = true
		options.Play = func(ctx context.Context, src io.ReadCloser, _, _ int, progress func(time.Duration)) error {
			if _, err := io.Copy(io.Discard, src); err != nil {
				return err
			}
			progress(200 * time.Millisecond)
			time.Sleep(2 * time.Millisecond)
			progress(time.Second)
			return ctx.Err()
		}
		options.Connect = func(context.Context, audiolive.Config) (audiolive.Session, error) {
			time.Sleep(40 * time.Millisecond)
			return session, nil
		}
		silence := make([]byte, 9600) // 200 ms of 24 kHz mono PCM16.
		signal := make([]byte, len(silence))
		signal[2401] = 2 // First threshold crossing at 50 ms within this frame.
		options.Capture = func(ctx context.Context, _ string, appendFrame func([]byte) error) error {
			time.Sleep(20 * time.Millisecond)
			if err := appendFrame(silence); err != nil {
				return err
			}
			time.Sleep(200 * time.Millisecond)
			if err := appendFrame(signal); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}
		wrote := make(chan struct{}, 2)
		session.append = func(context.Context, []byte) error {
			time.Sleep(7 * time.Millisecond)
			wrote <- struct{}{}
			return nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		stop := make(chan struct{})
		finished := make(chan terminalTranslationResult, 1)
		go func() { finished <- runTerminalTranslation(ctx, stop, options, nil) }()

		<-wrote
		zero, frame := 0.0, 200.0
		quiet := terminalTranslationFixtureAudio(silence)
		quiet.ElapsedMS = &zero
		session.emit(quiet)
		synctest.Wait()

		<-wrote
		time.Sleep(46 * time.Millisecond)
		session.emit(audiolive.Event{Type: "session.input_transcript.delta", Delta: "Private original", ElapsedMS: &frame})
		synctest.Wait()
		time.Sleep(100 * time.Millisecond)
		session.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Private translation", ElapsedMS: &frame})
		synctest.Wait()
		time.Sleep(30 * time.Millisecond)
		translated := terminalTranslationFixtureAudio(signal)
		translated.ElapsedMS = &frame
		session.emit(translated)
		synctest.Wait()
		close(stop)
		result := <-finished
		t.Cleanup(func() { require.NoError(t, result.Close()) })
		require.NoError(t, result.Err)
		timing := result.Timing
		require.NotNil(t, timing)
		require.True(t, timing.setupSucceeded)
		require.Equal(t, 40*time.Millisecond, timing.setupEnd.Sub(timing.start))
		require.Equal(t, 20*time.Millisecond, timing.firstCaptureFrame.Sub(timing.captureStart))
		require.Equal(t, 267*time.Millisecond, timing.inputSignalFrame.Sub(timing.start))
		require.Equal(t, 7*time.Millisecond, timing.inputWriteComplete.Sub(timing.inputWriteStart))
		require.Equal(t, 250*time.Millisecond, timing.inputSignalOffset)
		require.Equal(t, 67*time.Millisecond, timing.firstPCM.at.Sub(timing.start))
		require.Equal(t, 53*time.Millisecond, timing.original.at.Sub(timing.inputSignalFrame))
		require.Equal(t, 153*time.Millisecond, timing.translated.at.Sub(timing.inputSignalFrame))
		require.Equal(t, 183*time.Millisecond, timing.firstSignal.at.Sub(timing.inputSignalFrame))
		require.Equal(t, 250*time.Millisecond, timing.outputSignalOffset)
		require.Equal(t, &frame, timing.original.alignmentMS)
		require.Equal(t, &frame, timing.translated.alignmentMS)
		require.Equal(t, 2, timing.input.chunks)
		require.Equal(t, 207*time.Millisecond, timing.input.longestGap.duration)
		require.Equal(t, 7*time.Millisecond, timing.input.longestWrite.duration)
		require.Equal(t, timing.translated.at, timing.input.until)
		lines := strings.Join(timing.lines(), "\n")
		require.Equal(t, timing.firstPCM.at, timing.firstPlayerRead)
		require.Equal(t, timing.firstSignal.at, timing.playerSignalRead)
		require.Equal(t, timing.playerEnded, timing.playerSignalClock)
		require.Contains(t, lines, "24000 Hz, channels 1")
		require.Contains(t, lines, "Player clock reached signal")
		require.Contains(t, lines, "Stop to capture exit            0 ms")
		require.Contains(t, lines, "Stop to player exit             2 ms")
		require.Contains(t, lines, "from input frame +153 ms  alignment 200 ms")
		require.Contains(t, lines, "Last chunk to translated caption 153 ms  capture active")
		require.NotContains(t, lines, "Private")
		require.NotContains(t, lines, result.Directory)
	})
}

func TestTerminalTranslationInputTimingStopsAtTranslatedCaption(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var input terminalTranslationInputTiming
		first := time.Now()
		input.recordFrame(first)
		input.recordWrite(first, first.Add(time.Millisecond))
		time.Sleep(200 * time.Millisecond)
		second := time.Now()
		input.recordFrame(second)
		time.Sleep(3 * time.Second)
		output := input.stop()
		time.Sleep(time.Second)
		input.recordWrite(second, time.Now())
		input.recordFrame(time.Now())
		input.stop()
		require.Equal(t, output, input.until)
		require.Equal(t, 2, input.chunks)
		require.Equal(t, 200*time.Millisecond, input.longestGap.duration)
		require.Equal(t, 3*time.Second, input.longestWrite.duration)
		require.Equal(t, second, input.longestWrite.start)
		require.True(t, input.longestWrite.inProgress)
	})
}

func TestTerminalTranslationSignalMarkerKeepsSplitPCM16Alignment(t *testing.T) {
	var marker terminalTranslationSignalMarker
	marker.scan([]byte{0, 0, 0})
	require.False(t, marker.found)
	marker.scan([]byte{0x80, 0, 0})
	require.True(t, marker.found)
	require.EqualValues(t, 2, marker.bytes)
}
