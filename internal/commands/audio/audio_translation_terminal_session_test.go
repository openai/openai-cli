package audio

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/stretchr/testify/require"
)

type terminalTranslationSessionFixture struct {
	events     chan terminalTranslationReceived
	aborted    chan struct{}
	abortOnce  sync.Once
	append     func(context.Context, []byte) error
	finish     func(context.Context) error
	receivers  atomic.Int32
	concurrent atomic.Bool
}

func newTerminalTranslationSessionFixture() *terminalTranslationSessionFixture {
	return &terminalTranslationSessionFixture{events: make(chan terminalTranslationReceived, 16), aborted: make(chan struct{})}
}

func (s *terminalTranslationSessionFixture) Append(ctx context.Context, data []byte) error {
	if s.append != nil {
		return s.append(ctx, data)
	}
	return ctx.Err()
}

func (s *terminalTranslationSessionFixture) Receive(ctx context.Context) (audiolive.Event, error) {
	if s.receivers.Add(1) != 1 {
		s.concurrent.Store(true)
	}
	defer s.receivers.Add(-1)
	select {
	case item := <-s.events:
		return item.event, item.err
	case <-ctx.Done():
		return audiolive.Event{}, ctx.Err()
	case <-s.aborted:
		return audiolive.Event{}, io.EOF
	}
}

func (s *terminalTranslationSessionFixture) FinishInput(ctx context.Context) error {
	if s.finish != nil {
		return s.finish(ctx)
	}
	s.events <- terminalTranslationReceived{event: audiolive.Event{Type: "session.closed"}}
	return nil
}

func (s *terminalTranslationSessionFixture) Abort() {
	s.abortOnce.Do(func() { close(s.aborted) })
}

func (s *terminalTranslationSessionFixture) emit(event audiolive.Event) {
	s.events <- terminalTranslationReceived{event: event}
}

func terminalTranslationFixtureOptions(s *terminalTranslationSessionFixture) terminalTranslationOptions {
	return terminalTranslationOptions{
		Config: audiolive.Config{Language: "en"},
		Connect: func(context.Context, audiolive.Config) (audiolive.Session, error) {
			return s, nil
		},
		Capture: func(ctx context.Context, _ string, _ func([]byte) error) error {
			<-ctx.Done()
			return ctx.Err()
		},
		DrainTimeout: time.Second,
	}
}

func terminalTranslationFixtureAudio(data []byte) audiolive.Event {
	return audiolive.Event{Type: "session.output_audio.delta", Delta: base64.StdEncoding.EncodeToString(data)}
}

func terminalTranslationTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func terminalTranslationReadFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}

func TestTerminalTranslationStopFlushesCaptureBeforeFinishAndDrains(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(s)
	started, reaped := make(chan struct{}), make(chan struct{})
	var sent [][]byte
	s.append = func(ctx context.Context, data []byte) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sent = append(sent, append([]byte(nil), data...))
		return nil
	}
	options.Capture = func(ctx context.Context, device string, appendAudio func([]byte) error) error {
		defer close(reaped)
		if device != "synthetic microphone" {
			return errors.New("wrong capture device")
		}
		if err := appendAudio([]byte{1, 2}); err != nil {
			return err
		}
		close(started)
		<-ctx.Done()
		if err := appendAudio([]byte{3, 4}); err != nil {
			return err
		}
		return ctx.Err()
	}
	options.Device, options.Listen = "synthetic microphone", true
	var played []byte
	options.Play = func(_ context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		var err error
		played, err = io.ReadAll(reader)
		return err
	}
	s.finish = func(context.Context) error {
		select {
		case <-reaped:
		default:
			return errors.New("capture was not reaped before FinishInput")
		}
		s.emit(audiolive.Event{Type: "session.input_transcript.delta", Delta: "Hola."})
		s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Hello."})
		event := terminalTranslationFixtureAudio([]byte{0, 1, 2, 3})
		event.SampleRate, event.Channels = 48000, 2
		s.emit(event)
		s.emit(audiolive.Event{Type: "session.closed", Tokens: 17})
		return nil
	}
	stop := make(chan struct{})
	go func() { <-started; close(stop) }()
	var last terminalTranslationUpdate
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(update terminalTranslationUpdate) { last = update })
	t.Cleanup(func() { _ = result.Close() })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.Equal(t, [][]byte{{1, 2}, {3, 4}}, sent)
	require.Empty(t, result.Warning)
	require.Equal(t, []byte{0, 1, 2, 3}, terminalTranslationReadFile(t, result.AudioPath))
	require.False(t, result.SpeechAfterStop)
	require.True(t, bytes.HasPrefix(played, []byte{0, 1, 2, 3}), "the final word must play live")
	require.Equal(t, "Hola.", string(terminalTranslationReadFile(t, result.OriginalPath)))
	require.Equal(t, "Hello.", string(terminalTranslationReadFile(t, result.TranslationPath)))
	require.Equal(t, int64(4), result.AudioBytes)
	require.Equal(t, 48000, result.SampleRate)
	require.Equal(t, 2, result.Channels)
	require.Equal(t, "complete", last.State)
	require.Equal(t, int64(17), last.Tokens)
	require.False(t, s.concurrent.Load())
	require.Zero(t, s.receivers.Load())
	require.NoError(t, result.Close())
	_, err := os.Stat(result.Directory)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestTerminalTranslationStopBeforeFileEndsKeepsPartialCaptions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the synthetic FFmpeg helper uses a POSIX shell")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	// Return several chunks, then hold the input open until Stop.
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\n/bin/cat\nexec /bin/sleep 10\n"), 0700))
	path := filepath.Join(dir, "clip.pcm")
	require.NoError(t, os.WriteFile(path, make([]byte, 48000), 0600))
	file, err := audiomedia.OpenCaptureFile(path)
	require.NoError(t, err)
	defer file.Close()
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.File = file
	stop := make(chan struct{})
	var once sync.Once
	session.append = func(ctx context.Context, _ []byte) error {
		once.Do(func() { close(stop) })
		return ctx.Err()
	}
	session.finish = func(context.Context) error {
		session.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "First part."})
		session.emit(audiolive.Event{Type: "session.closed"})
		return nil
	}
	var last terminalTranslationUpdate
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(u terminalTranslationUpdate) { last = u })
	t.Cleanup(func() { require.NoError(t, result.Close()) })
	require.NoError(t, result.Err)
	require.False(t, result.Complete)
	require.Equal(t, "stopped", last.State)
	require.Equal(t, "First part.", string(terminalTranslationReadFile(t, result.TranslationPath)))
}

func TestTerminalTranslationRetainsCorrectedInputAndUsage(t *testing.T) {
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.Capture = func(context.Context, string, func([]byte) error) error { return nil }
	count, zero := int64(4), int64(0)
	first, second := "Hello world", "today."
	session.finish = func(context.Context) error {
		session.emit(audiolive.Event{Type: "session.input_transcript.delta", ItemID: "a", Delta: "Hel"})
		session.emit(audiolive.Event{Type: "session.input_transcript.delta", ItemID: "a", ContentIndex: 1, Delta: "Tod"})
		session.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Bonjour"})
		for _, final := range []audiolive.Event{
			{Type: "session.input_transcript.completed", ItemID: "a", Transcript: &first},
			{Type: "session.input_transcript.completed", ItemID: "a", ContentIndex: 1, Transcript: &second},
			{Type: "session.input_transcript.completed", ItemID: "a", Transcript: &first},
		} {
			session.emit(final)
		}
		session.emit(audiolive.Event{Type: "usage", InputTokens: &count, OutputTokens: &zero})
		session.emit(audiolive.Event{Type: "session.closed"})
		return nil
	}
	var last terminalTranslationUpdate
	result := runTerminalTranslation(terminalTranslationTestContext(t), make(chan struct{}), options, func(update terminalTranslationUpdate) { last = update })
	t.Cleanup(func() { require.NoError(t, result.Close()) })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.Equal(t, "Hello world today.", last.Original)
	require.Equal(t, last.Original, string(terminalTranslationReadFile(t, result.OriginalPath)))
	require.Nil(t, result.Timing)
	require.Equal(t, &count, last.InputTokens)
	require.Equal(t, &zero, last.OutputTokens)
}

func TestTerminalTranslationPublishesFirstCaptionsBeforeTick(t *testing.T) {
	for _, originalFirst := range []bool{true, false} {
		t.Run(map[bool]string{true: "original first", false: "translation first"}[originalFirst], func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				session := newTerminalTranslationSessionFixture()
				options := terminalTranslationFixtureOptions(session)
				allowInput := make(chan struct{})
				options.Capture = func(ctx context.Context, _ string, appendAudio func([]byte) error) error {
					select {
					case <-allowInput:
					case <-ctx.Done():
						return ctx.Err()
					}
					if err := appendAudio([]byte{0, 0}); err != nil {
						return err
					}
					<-ctx.Done()
					return ctx.Err()
				}
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				stop := make(chan struct{})
				finished := make(chan error, 1)
				updates := make(chan terminalTranslationUpdate, 16)
				go func() {
					result := runTerminalTranslation(ctx, stop, options, func(update terminalTranslationUpdate) {
						updates <- update
					})
					finished <- errors.Join(result.Err, result.Close())
				}()
				synctest.Wait()
				require.Len(t, updates, 2)
				require.Equal(t, "connecting", (<-updates).State)
				require.Equal(t, "opening capture", (<-updates).State)
				close(allowInput)
				synctest.Wait()
				require.Len(t, updates, 1)
				require.Equal(t, "listening", (<-updates).State)
				initialTime := time.Now()
				const input, output = "session.input_transcript.delta", "session.output_transcript.delta"
				frameAlignment := 200.0
				whitespace := strings.Repeat(" ", 4096)
				session.emit(audiolive.Event{Type: input, Delta: whitespace, ElapsedMS: &frameAlignment})
				session.emit(audiolive.Event{Type: output, Delta: whitespace, ElapsedMS: &frameAlignment})
				synctest.Wait()
				require.Empty(t, updates, "whitespace should not trigger first-caption publication")

				first := audiolive.Event{Type: input, Delta: "Hello", ElapsedMS: &frameAlignment}
				second := audiolive.Event{Type: output, Delta: "Bonjour", ElapsedMS: &frameAlignment}
				if !originalFirst {
					first, second = second, first
				}
				session.emit(first)
				synctest.Wait()
				require.Len(t, updates, 1)
				require.Equal(t, initialTime, time.Now(), "the first caption must publish before any clock tick")
				require.False(t, (<-updates).HasLatency)

				time.Sleep(20 * time.Millisecond)
				session.emit(second)
				synctest.Wait()
				require.Len(t, updates, 1)
				latest := <-updates
				require.Equal(t, "Hello", strings.TrimSpace(strings.TrimPrefix(latest.Original, "…")))
				require.Equal(t, "Bonjour", strings.TrimSpace(strings.TrimPrefix(latest.Translation, "…")))
				require.False(t, latest.HasLatency, "independent captions do not measure the delay of one phrase")

				audio := audiolive.Event{Type: "session.output_audio.delta", Delta: "AAA="}
				session.emit(audio)
				synctest.Wait()
				time.Sleep(5 * time.Millisecond)
				session.emit(audiolive.Event{Type: input, Delta: " there"})
				session.emit(audiolive.Event{Type: output, Delta: " à tous"})
				synctest.Wait()
				require.Empty(t, updates, "later captions should still coalesce")
				time.Sleep(10 * time.Millisecond)
				synctest.Wait()
				require.Empty(t, updates, "the burst must respect the refresh interval")
				time.Sleep(time.Millisecond)
				synctest.Wait()
				require.Len(t, updates, 1)
				latest = <-updates
				require.Equal(t, "Hello there", strings.TrimSpace(strings.TrimPrefix(latest.Original, "…")))
				require.Equal(t, "Bonjour à tous", strings.TrimSpace(strings.TrimPrefix(latest.Translation, "…")))

				session.emit(audio)
				synctest.Wait()
				time.Sleep(49 * time.Millisecond)
				synctest.Wait()
				require.Empty(t, updates, "waveform updates keep their own slower cadence")
				time.Sleep(time.Millisecond)
				synctest.Wait()
				require.Len(t, updates, 1)
				require.EqualValues(t, 4, (<-updates).AudioBytes)

				time.Sleep(55 * time.Millisecond)
				idleTime := time.Now()
				session.emit(audiolive.Event{Type: output, Delta: " !"})
				synctest.Wait()
				require.Len(t, updates, 1, "an idle display should update on arrival")
				require.Equal(t, idleTime, time.Now())
				require.Contains(t, (<-updates).Translation, "Bonjour à tous !")
				close(stop)
				require.NoError(t, <-finished)
			})
		})
	}
}

func TestTerminalTranslationAbortReapsCaptureReceiveAndBlockedPlayback(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(s)
	captureDone, playStarted, playDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	options.Capture = func(ctx context.Context, _ string, _ func([]byte) error) error {
		defer close(captureDone)
		<-ctx.Done()
		return ctx.Err()
	}
	options.Listen = true
	options.Play = func(_ context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		defer close(playDone)
		if _, err := io.ReadFull(reader, make([]byte, 2)); err != nil {
			return err
		}
		close(playStarted)
		_, err := io.Copy(io.Discard, reader)
		return err
	}
	var finished atomic.Bool
	s.finish = func(context.Context) error { finished.Store(true); return nil }
	s.emit(terminalTranslationFixtureAudio([]byte{1, 2}))
	ctx, cancel := context.WithCancel(terminalTranslationTestContext(t))
	go func() { <-playStarted; cancel() }()
	result := runTerminalTranslation(ctx, nil, options, nil)
	t.Cleanup(func() { _ = result.Close() })
	require.ErrorIs(t, result.Err, context.Canceled)
	require.False(t, result.Complete)
	require.False(t, finished.Load())
	for _, done := range []<-chan struct{}{captureDone, playDone, s.aborted} {
		select {
		case <-done:
		default:
			t.Fatal("worker remained active after return")
		}
	}
	require.Zero(t, s.receivers.Load())
	require.Equal(t, []byte{1, 2}, terminalTranslationReadFile(t, result.AudioPath))
}

func TestTerminalTranslationFirstSoundAfterStop(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	opts := terminalTranslationFixtureOptions(s)
	stop := make(chan struct{})
	s.emit(terminalTranslationFixtureAudio(make([]byte, 9600)))
	s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Hola"})
	s.finish = func(context.Context) error {
		s.emit(terminalTranslationFixtureAudio([]byte{0, 10}))
		s.emit(audiolive.Event{Type: "session.closed"})
		return nil
	}
	var once sync.Once
	got := runTerminalTranslation(terminalTranslationTestContext(t), stop, opts, func(state terminalTranslationUpdate) {
		if state.Translation != "" {
			once.Do(func() { close(stop) })
		}
	})
	t.Cleanup(func() { require.NoError(t, got.Close()) })
	require.NoError(t, got.Err)
	require.True(t, got.FirstSoundAfterStop)
}

func TestTerminalTranslationDoesNotOfferReplayForSilentTail(t *testing.T) {
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.Listen = true
	options.Play = func(context.Context, io.ReadCloser, int, int, func(time.Duration)) error {
		t.Error("Stop unexpectedly restarted the player")
		return nil
	}
	stop := make(chan struct{})
	options.Capture = func(ctx context.Context, _ string, _ func([]byte) error) error {
		close(stop)
		<-ctx.Done()
		return ctx.Err()
	}
	session.finish = func(context.Context) error {
		session.emit(terminalTranslationFixtureAudio(make([]byte, 4800)))
		session.emit(audiolive.Event{Type: "session.closed"})
		return nil
	}
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, nil)
	t.Cleanup(func() { require.NoError(t, result.Close()) })
	require.NoError(t, result.Err)
	require.Equal(t, int64(4800), result.AudioBytes)
	require.False(t, result.SpeechAfterStop)
}

func TestTerminalTranslationAbortBeforeDrainDoesNotFinishInput(t *testing.T) {
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.Capture = func(context.Context, string, func([]byte) error) error { return nil }
	var finished atomic.Bool
	session.finish = func(context.Context) error { finished.Store(true); return nil }

	ctx, cancel := context.WithCancel(terminalTranslationTestContext(t))
	defer cancel()
	result := runTerminalTranslation(ctx, nil, options, func(update terminalTranslationUpdate) {
		if update.State == "stopping" {
			cancel()
		}
	})
	t.Cleanup(func() { require.NoError(t, result.Close()) })
	require.ErrorIs(t, result.Err, context.Canceled)
	require.False(t, finished.Load())
}

func TestTerminalTranslationStopBoundsBlockedAppendAndPreservesTailFailure(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		t.Run(map[bool]string{false: "final callback failure", true: "blocked append"}[blocked], func(t *testing.T) {
			s := newTerminalTranslationSessionFixture()
			options := terminalTranslationFixtureOptions(s)
			options.DrainTimeout, options.AppendTimeout = 20*time.Millisecond, time.Hour
			failure := errors.New("private synthetic append failure")
			started, stop := make(chan struct{}), make(chan struct{})
			s.append = func(ctx context.Context, _ []byte) error {
				if blocked {
					close(started)
					<-ctx.Done()
					return ctx.Err()
				}
				return failure
			}
			options.Capture = func(ctx context.Context, _ string, appendAudio func([]byte) error) error {
				if !blocked {
					close(started)
					<-ctx.Done()
				}
				_ = appendAudio([]byte{1, 2})
				return ctx.Err() // CapturePCM prioritizes capture cancellation over callback failure.
			}
			go func() { <-started; close(stop) }()
			result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, nil)
			t.Cleanup(func() { _ = result.Close() })
			require.False(t, result.Complete)
			if blocked {
				require.ErrorIs(t, result.Err, context.DeadlineExceeded)
			} else {
				require.ErrorIs(t, result.Err, failure)
			}
			require.NotContains(t, result.Err.Error(), failure.Error())
			require.Zero(t, s.receivers.Load())
		})
	}
}

func TestTerminalTranslationPartialFailuresKeepReceivedFiles(t *testing.T) {
	for _, phase := range []string{"receive", "service", "capture", "finish", "drain"} {
		t.Run(phase, func(t *testing.T) {
			s := newTerminalTranslationSessionFixture()
			options := terminalTranslationFixtureOptions(s)
			options.DrainTimeout = 30 * time.Millisecond
			failure := errors.New("private synthetic " + phase)
			stop := make(chan struct{})
			var stopOnce sync.Once
			s.emit(terminalTranslationFixtureAudio([]byte{1, 2}))
			s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Partial result."})
			switch phase {
			case "receive":
				s.events <- terminalTranslationReceived{err: io.EOF}
			case "service":
				s.emit(audiolive.Event{Type: "error", Message: "An API usage limit blocked translation."})
			case "capture":
				options.Capture = func(ctx context.Context, _ string, _ func([]byte) error) error {
					<-ctx.Done()
					return failure
				}
			case "finish":
				s.finish = func(context.Context) error { return failure }
			case "drain":
				s.finish = func(context.Context) error { return nil }
			}
			result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(update terminalTranslationUpdate) {
				if update.Translation != "" {
					stopOnce.Do(func() { close(stop) })
				}
			})
			t.Cleanup(func() { _ = result.Close() })
			require.Error(t, result.Err)
			require.False(t, result.Complete)
			require.NotContains(t, result.Err.Error(), "private synthetic")
			require.Equal(t, []byte{1, 2}, terminalTranslationReadFile(t, result.AudioPath))
			require.Equal(t, "Partial result.", string(terminalTranslationReadFile(t, result.TranslationPath)))
			if phase == "capture" || phase == "finish" {
				require.ErrorIs(t, result.Err, failure)
			}
		})
	}
}

func TestTerminalTranslationRejectsInvalidAudioWithoutCorruptingEarlierAudio(t *testing.T) {
	for name, invalid := range map[string]audiolive.Event{
		"base64":             {Delta: "AAEA!"},
		"sample":             {Delta: "AQ=="},
		"format":             {Delta: "AQI=", Format: "mp3"},
		"rate":               {Delta: "AQI=", SampleRate: -1},
		"channels":           {Delta: "AQI=", Channels: -1},
		"alignment overflow": {Delta: "AQI=", Channels: 65536},
		"changed format":     {Delta: "AQI=", SampleRate: 48000},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTerminalTranslationSessionFixture()
			s.emit(terminalTranslationFixtureAudio([]byte{1, 2}))
			invalid.Type = "session.output_audio.delta"
			s.emit(invalid)
			result := runTerminalTranslation(terminalTranslationTestContext(t), nil, terminalTranslationFixtureOptions(s), nil)
			t.Cleanup(func() { _ = result.Close() })
			require.Error(t, result.Err)
			require.False(t, result.Complete)
			require.Equal(t, int64(2), result.AudioBytes)
			require.Equal(t, []byte{1, 2}, terminalTranslationReadFile(t, result.AudioPath))
		})
	}
}

func TestTerminalTranslationPlaybackDrainsAnAudioBurst(t *testing.T) {
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.Listen = true
	endOfInput := make(chan struct{})
	options.Capture = func(ctx context.Context, _ string, _ func([]byte) error) error {
		select {
		case <-endOfInput:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var played []byte
	options.Play = func(ctx context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		// Hold the consumer until the session has retained the entire burst.
		select {
		case <-endOfInput:
		case <-ctx.Done():
			return ctx.Err()
		}
		var err error
		played, err = io.ReadAll(reader)
		return err
	}
	pcm := bytes.Repeat([]byte{12, 34, 56, 78}, 292800)
	session.emit(terminalTranslationFixtureAudio(pcm))
	session.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Translated speech."})

	var once sync.Once
	result := runTerminalTranslation(terminalTranslationTestContext(t), nil, options, func(update terminalTranslationUpdate) {
		if update.Translation != "" {
			once.Do(func() { close(endOfInput) })
		}
	})
	t.Cleanup(func() { _ = result.Close() })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.Empty(t, result.Warning)
	require.Equal(t, append(bytes.Clone(pcm), make([]byte, 2*audiomedia.PCMPlaybackTailFrames(24000, 1))...), played)
	require.Equal(t, pcm, terminalTranslationReadFile(t, result.AudioPath))
	require.Equal(t, "Translated speech.", string(terminalTranslationReadFile(t, result.TranslationPath)))
}

func TestTerminalTranslationBoundedPlaybackRetainsLargeAudioAndCaptions(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(s)
	options.Listen = true
	// Keep the player blocked until capture stops. It must not block captions.
	release := make(chan struct{})
	s.finish = func(context.Context) error {
		close(release)
		s.emit(audiolive.Event{Type: "session.closed"})
		return nil
	}
	options.Play = func(ctx context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			_, err := io.Copy(io.Discard, reader)
			return err
		}
	}
	pcm := bytes.Repeat([]byte{12, 34}, 400000)
	caption := strings.Repeat("猫 speaks.\n", 2000)
	s.emit(terminalTranslationFixtureAudio(pcm))
	s.emit(audiolive.Event{Type: "session.input_transcript.delta", Delta: caption})
	s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: caption})
	stop := make(chan struct{})
	var once sync.Once
	var last terminalTranslationUpdate
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(update terminalTranslationUpdate) {
		last = update
		if update.Translation != "" {
			once.Do(func() { close(stop) })
		}
	})
	t.Cleanup(func() { _ = result.Close() })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.Empty(t, result.Warning)
	require.Equal(t, pcm, terminalTranslationReadFile(t, result.AudioPath))
	require.Equal(t, caption, string(terminalTranslationReadFile(t, result.OriginalPath)))
	require.Equal(t, caption, string(terminalTranslationReadFile(t, result.TranslationPath)))
	require.LessOrEqual(t, len(last.Original), 4099)
	require.LessOrEqual(t, len(last.Translation), 4099)
	require.True(t, utf8.ValidString(last.Translation))
	require.True(t, strings.HasPrefix(last.Translation, "…"))
}

func TestTerminalTranslationStopInterruptsPlaybackAfterInputEnds(t *testing.T) {
	session := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(session)
	options.Listen = true
	options.Capture = func(context.Context, string, func([]byte) error) error { return nil }
	stop := make(chan struct{})
	options.Play = func(ctx context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		// The player has consumed the recording but still has audio queued at the device.
		if _, err := io.Copy(io.Discard, reader); err != nil {
			return err
		}
		close(stop)
		<-ctx.Done()
		return ctx.Err()
	}
	session.emit(terminalTranslationFixtureAudio([]byte{1, 2}))
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, nil)
	t.Cleanup(func() { _ = result.Close() })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.Empty(t, result.Warning)
	require.Equal(t, []byte{1, 2}, terminalTranslationReadFile(t, result.AudioPath))
}

func TestTerminalTranslationFinishesAudioAfterNetworkDrain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		session := newTerminalTranslationSessionFixture()
		options := terminalTranslationFixtureOptions(session)
		options.Capture = func(context.Context, string, func([]byte) error) error { return nil }
		options.Listen = true
		options.DrainTimeout = 100 * time.Millisecond
		pcm := bytes.Repeat([]byte{0x20, 0x14}, 24000)
		session.emit(terminalTranslationFixtureAudio(pcm))
		finished := false
		options.Play = func(ctx context.Context, reader io.ReadCloser, rate, channels int, _ func(time.Duration)) error {
			size, err := io.Copy(io.Discard, reader)
			if err != nil {
				return err
			}
			select {
			case <-time.After(terminalTranslationDuration(size, rate, channels)):
				finished = true
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		result := runTerminalTranslation(t.Context(), nil, options, nil)
		t.Cleanup(func() { require.NoError(t, result.Close()) })
		require.NoError(t, result.Err)
		require.True(t, finished, "the network deadline cut off healthy playback")
		require.Empty(t, result.Warning)
		require.False(t, result.SpeechAfterStop)
	})
}

func TestTerminalTranslationPlaybackFailureDoesNotDiscardRecording(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	options := terminalTranslationFixtureOptions(s)
	options.Listen = true
	options.Play = func(context.Context, io.ReadCloser, int, int, func(time.Duration)) error {
		return errors.New("private helper path and diagnostic")
	}
	s.emit(terminalTranslationFixtureAudio([]byte{1, 2}))
	stop := make(chan struct{})
	var once sync.Once
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(update terminalTranslationUpdate) {
		if update.Warning != "" {
			once.Do(func() { close(stop) })
		}
	})
	t.Cleanup(func() { _ = result.Close() })
	require.NoError(t, result.Err)
	require.True(t, result.Complete)
	require.NotEmpty(t, result.Warning)
	require.NotContains(t, result.Warning, "private")
	require.Equal(t, []byte{1, 2}, terminalTranslationReadFile(t, result.AudioPath))
}

func TestTerminalTranslationStopDuringOpeningJoinsWithoutCapture(t *testing.T) {
	stop, entered, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	options := terminalTranslationOptions{
		Connect: func(ctx context.Context, _ audiolive.Config) (audiolive.Session, error) {
			defer close(returned)
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		},
		Capture: func(context.Context, string, func([]byte) error) error { panic("unexpected microphone capture") },
	}
	go func() { <-entered; close(stop) }()
	result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, nil)
	require.NoError(t, result.Err)
	require.Empty(t, result.Directory)
	select {
	case <-returned:
	default:
		t.Fatal("Connect remained active after return")
	}
	options.Connect = func(context.Context, audiolive.Config) (audiolive.Session, error) { panic("already stopped") }
	result = runTerminalTranslation(terminalTranslationTestContext(t), stop, options, nil)
	require.NoError(t, result.Err)
}

func TestTerminalTranslationRecordingCleanupPreservesUnownedFiles(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	extra := filepath.Join(stage.directory, "keep.txt")
	require.NoError(t, os.WriteFile(extra, []byte("unowned"), 0600))
	t.Cleanup(func() { _ = os.Remove(extra); _ = os.Remove(stage.directory) })
	if runtime.GOOS != "windows" {
		for _, name := range stage.names {
			info, err := os.Stat(filepath.Join(stage.directory, name))
			require.NoError(t, err)
			require.Zero(t, info.Mode().Perm()&0077)
		}
	}
	require.Error(t, stage.close())
	require.Equal(t, "unowned", string(terminalTranslationReadFile(t, extra)))
	for _, name := range stage.names {
		_, err := os.Stat(filepath.Join(stage.directory, name))
		require.ErrorIs(t, err, os.ErrNotExist)
	}
}

func TestTerminalTranslationRecordingReaderPinsOriginalAndCleanupPreservesReplacement(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = stage.close()
		_ = os.Remove(filepath.Join(stage.directory, "translation.pcm"))
		_ = os.Remove(filepath.Join(stage.directory, "moved.pcm"))
		_ = os.Remove(stage.directory)
	})
	_, err = stage.files[0].Write([]byte{1, 2, 3, 4})
	require.NoError(t, err)
	_, err = stage.reader("translation.pcm")
	require.Error(t, err, "export must wait for worker completion")
	require.NoError(t, stage.finish())
	path := filepath.Join(stage.directory, "translation.pcm")
	require.NoError(t, os.Rename(path, filepath.Join(stage.directory, "moved.pcm")))
	require.NoError(t, os.WriteFile(path, []byte("replacement"), 0600))
	reader, err := stage.reader("translation.pcm")
	require.NoError(t, err)
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, []byte{1, 2, 3, 4}, data)
	require.Error(t, stage.close())
	require.Equal(t, "replacement", string(terminalTranslationReadFile(t, path)))
	_, err = stage.reader("translation.pcm")
	require.Error(t, err, "Close must release the original descriptor")
}

func TestTerminalTranslationRecordingReaderRejectsChangedOriginal(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { _ = stage.close() })
	_, err = stage.files[0].Write([]byte{1, 2})
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	_, err = stage.files[0].Write([]byte{3, 4})
	require.NoError(t, err)
	_, err = stage.reader("translation.pcm")
	require.ErrorContains(t, err, "changed")
}

func TestTerminalTranslationPlaybackReaderDrainsOrUnblocks(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { _ = stage.close() })
	file := stage.files[0]
	_, err = file.Write([]byte{1, 2, 3, 4})
	require.NoError(t, err)

	reader := newTerminalTranslationPCMReader(file, 24000, 1)
	reader.publishRange(0, 2)
	reader.finish()
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, append([]byte{1, 2}, make([]byte, 2*audiomedia.PCMPlaybackTailFrames(24000, 1))...), data)
	require.True(t, reader.drained())
	require.NoError(t, reader.Close())

	reader = newTerminalTranslationPCMReader(file, 24000, 1)
	done := make(chan error, 1)
	go func() { _, err := reader.Read(make([]byte, 1)); done <- err }()
	require.NoError(t, reader.Close())
	select {
	case err := <-done:
		require.ErrorIs(t, err, io.EOF)
	case <-terminalTranslationTestContext(t).Done():
		t.Fatal("Close did not unblock Read")
	}
	require.False(t, reader.drained())
	require.Equal(t, []byte{1, 2, 3, 4}, terminalTranslationReadFile(t, filepath.Join(stage.directory, stage.names[0])))
}

func TestTerminalTranslationPlaybackResumesAfterIdle(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	file := stage.files[0]
	synctest.Test(t, func(t *testing.T) {
		const rate, channels = 1000, 3
		const align = channels * 2
		reader := newTerminalTranslationPCMReader(file, rate, channels)
		var stored, played bytes.Buffer
		var mu sync.Mutex
		snapshot := func() []byte {
			mu.Lock()
			defer mu.Unlock()
			return bytes.Clone(played.Bytes())
		}
		done := make(chan error, 1)
		go func() {
			block := make([]byte, 5) // Deliberately split both samples and frames.
			for {
				n, err := reader.Read(block)
				mu.Lock()
				played.Write(block[:n])
				mu.Unlock()
				if err != nil {
					done <- err
					return
				}
			}
		}()
		publish := func(data []byte) {
			t.Helper()
			_, err := file.Write(data)
			require.NoError(t, err)
			stored.Write(data)
			reader.publishRange(0, int64(stored.Len()))
			synctest.Wait()
		}

		publish([]byte{1, 2, 3})
		time.Sleep(time.Minute)
		require.Equal(t, stored.Bytes(), snapshot(), "keep partial samples intact")
		publish([]byte{4, 5, 6})
		for range 4 {
			time.Sleep(20 * time.Millisecond)
			publish(bytes.Repeat([]byte{0x5a}, 20*align))
		}
		require.Equal(t, stored.Bytes(), snapshot(), "uninterrupted input receives no padding")

		tail := make([]byte, align*audiomedia.PCMPlaybackTailFrames(rate, channels))
		time.Sleep(time.Minute)
		synctest.Wait()
		expected := append(bytes.Clone(stored.Bytes()), tail...)
		require.Equal(t, expected, snapshot())
		time.Sleep(time.Hour)
		synctest.Wait()
		require.Equal(t, expected, snapshot(), "flush only once during a long pause")

		resumed := []byte{7, 8, 9, 10, 11, 12}
		publish(resumed)
		expected = append(expected, resumed...)
		require.Equal(t, expected, snapshot(), "deliver resumed speech immediately")
		require.NoError(t, reader.Close()) // Explicit Stop must discard pending padding.
		require.ErrorIs(t, <-done, io.EOF)
		require.False(t, reader.drained())
		require.Equal(t, expected, snapshot())
		require.Equal(t, stored.Bytes(), terminalTranslationReadFile(t, file.Name()))
	})
}

func TestTerminalTranslationDuringPartialPlaybackPadding(t *testing.T) {
	for _, action := range []string{"finish", "resume then finish", "stop"} {
		t.Run(action, func(t *testing.T) {
			stage, err := newTerminalTranslationStage()
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, stage.close()) })
			file := stage.files[0]
			pcm := []byte{1, 2, 3, 4, 5, 6, 7, 8}
			_, err = file.Write(pcm)
			require.NoError(t, err)
			synctest.Test(t, func(t *testing.T) {
				reader := newTerminalTranslationPCMReader(file, 1000, 2)
				reader.publishRange(0, 4)
				frame := make([]byte, 4)
				_, err := io.ReadFull(reader, frame)
				require.NoError(t, err)
				require.Equal(t, pcm[:4], frame)
				_, err = io.ReadFull(reader, frame[:1])
				require.NoError(t, err)
				require.Zero(t, frame[0])

				tail := make([]byte, 4*audiomedia.PCMPlaybackTailFrames(1000, 2))
				expected := bytes.Clone(tail[1:])
				switch action {
				case "stop":
					require.NoError(t, reader.Close())
					expected = nil
				case "resume then finish":
					reader.publishRange(0, 8)
					reader.finish()
					expected = append(expected, pcm[4:]...)
					expected = append(expected, tail...)
				default:
					reader.finish()
				}
				actual, err := io.ReadAll(reader)
				require.NoError(t, err)
				require.True(t, bytes.Equal(expected, actual))
				require.Equal(t, action != "stop", reader.drained())
			})
		})
	}
}

func TestTerminalTranslationStopTrimsOnlyTrailingSilence(t *testing.T) {
	const rate = 24000
	// Keep a very quiet final sample in the left channel, including its entire stereo frame.
	first := bytes.Repeat([]byte{0, 16, 0, 0}, rate/2)
	pause := make([]byte, 12*rate*4)
	last := bytes.Repeat([]byte{0, 0, 0, 8}, rate/2)
	last = append(last, 0xb0, 0xff, 0, 0)
	tail := bytes.Repeat([]byte{1, 0, 0, 0}, 10*rate)
	want := bytes.Join([][]byte{first, pause, last, tail[:rate]}, nil)
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "before stop", true: "after stop"}[late], func(t *testing.T) {
			s := newTerminalTranslationSessionFixture()
			options := terminalTranslationFixtureOptions(s)
			stop := make(chan struct{})
			emit := func(pcm []byte) {
				event := terminalTranslationFixtureAudio(pcm)
				event.SampleRate, event.Channels = rate, 2
				s.emit(event)
			}
			emit(first)
			emit(pause)
			if !late {
				emit(last)
				emit(tail)
			}
			s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Buenos días."})
			s.finish = func(context.Context) error {
				if late {
					emit(bytes.Join([][]byte{last, tail}, nil))
				}
				s.emit(audiolive.Event{Type: "session.closed"})
				return nil
			}
			var once sync.Once
			var final terminalTranslationUpdate
			result := runTerminalTranslation(terminalTranslationTestContext(t), stop, options, func(update terminalTranslationUpdate) {
				if update.Translation != "" {
					once.Do(func() { close(stop) })
				}
				final = update
			})
			t.Cleanup(func() { require.NoError(t, result.Close()) })
			require.NoError(t, result.Err)
			require.True(t, result.Complete)
			require.Equal(t, int64(len(want)), result.AudioBytes)
			require.Equal(t, result.AudioBytes, final.AudioBytes)
			require.Equal(t, want, terminalTranslationReadFile(t, result.AudioPath))
			require.Greater(t, final.Peaks[len(final.Peaks)*95/100], 0.01)
			folder := t.TempDir()
			_, err := saveTerminalTranslation(t.Context(), result, folder)
			require.NoError(t, err)
			list, err := listTranslationHistory(t.Context(), folder)
			require.NoError(t, err)
			require.Len(t, list.Items, 1)
			recording, err := openTranslationHistory(t.Context(), folder, list.Items[0])
			require.NoError(t, err)
			defer recording.Close()
			pcm, err := recording.PCM()
			require.NoError(t, err)
			data, err := io.ReadAll(pcm)
			require.NoError(t, err)
			require.Equal(t, want, data)
		})
	}
}

func TestTerminalTranslationSingleStopPlaysLateSpeechWithoutSilentTail(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newTerminalTranslationSessionFixture()
		opts := terminalTranslationFixtureOptions(s)
		opts.Listen, opts.DrainTimeout = true, 15*time.Second
		stop := make(chan struct{})
		captured := make(chan struct{})
		opts.Capture = func(ctx context.Context, _ string, send func([]byte) error) error {
			defer close(captured)
			if err := send([]byte{0, 1}); err != nil {
				return err
			}
			<-ctx.Done()
			return ctx.Err()
		}
		first := bytes.Repeat([]byte{0, 8}, 2400)
		last := bytes.Repeat([]byte{0, 13}, 4800)
		latePlayed := make(chan struct{}, 1)
		var live bytes.Buffer
		opts.Play = func(_ context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
			buf := make([]byte, 4096)
			for {
				n, err := reader.Read(buf)
				live.Write(buf[:n])
				if bytes.Contains(live.Bytes(), last) {
					select {
					case latePlayed <- struct{}{}:
					default:
					}
				}
				if errors.Is(err, io.EOF) {
					return nil
				}
				if err != nil {
					return err
				}
			}
		}
		s.finish = func(context.Context) error {
			time.Sleep(1750 * time.Millisecond)
			s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: " once."})
			s.emit(terminalTranslationFixtureAudio(append(bytes.Clone(last), make([]byte, 10*48000)...)))
			time.Sleep(8 * time.Second)
			s.emit(audiolive.Event{Type: "session.closed"})
			return nil
		}
		result := make(chan terminalTranslationResult, 1)
		go func() { result <- runTerminalTranslation(t.Context(), stop, opts, nil) }()
		synctest.Wait()
		s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "El tren llega a las"})
		s.emit(terminalTranslationFixtureAudio(first))
		synctest.Wait()
		close(stop)
		synctest.Wait()
		select {
		case <-captured:
		default:
			t.Fatal("capture still active after Space")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		require.Len(t, latePlayed, 1, "late speech must play before the service closes")
		got := <-result
		t.Cleanup(func() { require.NoError(t, got.Close()) })
		require.Less(t, live.Len(), 48000, "the player must not queue ten extra seconds")
		require.NoError(t, got.Err)
		require.True(t, got.Complete)
		require.Empty(t, got.Warning)
		require.Equal(t, "El tren llega a las once.", string(terminalTranslationReadFile(t, got.TranslationPath)))
		require.Equal(t, bytes.Join([][]byte{first, last, make([]byte, 12000)}, nil), terminalTranslationReadFile(t, got.AudioPath))
	})
}

func TestTranslationSilentTailPreservesQuietAndShortRecordings(t *testing.T) {
	counter := &terminalTranslationCount{}
	for _, data := range [][]byte{{0}, {0, 0x80}, {0xff, 1, 0}} {
		_, err := counter.Write(data)
		require.NoError(t, err)
	}
	require.Equal(t, int64(4), counter.lastSound)
	for _, tc := range []struct{ size, sound, keep int64 }{
		{48004, 4, 12004}, // Exactly one second of trailing silence.
		{48002, 4, 48002},
		{96000, 0, 96000}, // No reliable signal boundary.
		{96000, 96000, 96000},
	} {
		update := terminalTranslationUpdate{SampleRate: 24000, Channels: 1, AudioBytes: tc.size}
		require.Equal(t, tc.keep, translationRecordingEnd(update, tc.sound))
	}
}

func TestTranslationLiveRangeBoundsInitialSilence(t *testing.T) {
	const second = 48000
	update := terminalTranslationUpdate{SampleRate: 24000, Channels: 1, AudioBytes: 10 * second}
	counter := terminalTranslationCount{bytes: update.AudioBytes}
	start, end := counter.liveRange(update, 0, false)
	require.Zero(t, start)
	require.EqualValues(t, second/4, end)

	counter.firstSound, counter.lastSound = 9*second+2, update.AudioBytes
	start, end = counter.liveRange(update, counter.lastSound, false)
	require.EqualValues(t, 9*second-second/10, start)
	require.Equal(t, update.AudioBytes, end)
}

func TestTranslationLivePlayerSkipsSilenceBehindUnreadSpeech(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "queued")
	require.NoError(t, err)
	defer f.Close()
	first, last := bytes.Repeat([]byte{0, 4}, 2400), bytes.Repeat([]byte{0, 6}, 2400)
	data := bytes.Join([][]byte{first, make([]byte, 480000), last, make([]byte, 480000), first}, nil)
	_, err = f.Write(data)
	require.NoError(t, err)
	reader := newTerminalTranslationPCMReader(f, 24000, 1)
	reader.publishRange(0, 4800)
	reader.publishRange(484800, 489600)
	reader.publishRange(969600, 974400)
	start := time.Now()
	end := reader.finish()
	require.Less(t, end.Sub(start), time.Second)
	var played bytes.Buffer
	_, err = io.CopyBuffer(&played, reader, make([]byte, 8191))
	require.NoError(t, err)
	want := bytes.Join([][]byte{first, last, first, make([]byte, 2*audiomedia.PCMPlaybackTailFrames(24000, 1))}, nil)
	require.Equal(t, len(want), played.Len())
	require.True(t, bytes.Equal(want, played.Bytes()))
}

func TestTranslationReplaySkipsOnlyLongInitialMicrophoneSilence(t *testing.T) {
	for _, lead := range []time.Duration{200 * time.Millisecond, 2400 * time.Millisecond} {
		s := newTerminalTranslationSessionFixture()
		opts := terminalTranslationFixtureOptions(s)
		silence := make([]byte, 48000*lead/time.Second)
		speech := bytes.Repeat([]byte{1, 3}, 2400)
		s.emit(terminalTranslationFixtureAudio(silence[:len(silence)/2]))
		s.emit(terminalTranslationFixtureAudio(append(bytes.Clone(silence[len(silence)/2:]), speech...)))
		s.emit(terminalTranslationFixtureAudio(silence))
		s.emit(terminalTranslationFixtureAudio(speech))
		s.emit(audiolive.Event{Type: "session.closed"})
		got := runTerminalTranslation(terminalTranslationTestContext(t), nil, opts, nil)
		t.Cleanup(func() { require.NoError(t, got.Close()) })
		require.NoError(t, got.Err)
		if lead >= time.Second {
			require.Equal(t, lead-100*time.Millisecond, got.ReplayStart)
		} else {
			require.Zero(t, got.ReplayStart)
		}
		require.Equal(t, bytes.Join([][]byte{silence, speech, silence, speech}, nil), terminalTranslationReadFile(t, got.AudioPath))
	}
}

func TestTranslationLiveQuietPacketsDoNotBuildPlaybackBacklog(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "quiet")
	require.NoError(t, err)
	defer f.Close()
	// A synthetic stereo stream at 1 kHz starts and ends with speech.
	speech := bytes.Repeat([]byte{0, 8, 0, 9}, 200)
	quiet := make([]byte, 40000)
	data := bytes.Join([][]byte{speech, quiet, speech}, nil)
	_, err = f.Write(data)
	require.NoError(t, err)
	synctest.Test(t, func(t *testing.T) {
		p := newTerminalTranslationPCMReader(f, 1000, 2)
		p.publishRange(0, 800)
		p.publishQuiet(800, 1600)
		require.EqualValues(t, 800, p.end, "do not queue behind unread speech")
		buf := make([]byte, 800)
		_, err := io.ReadFull(p, buf)
		require.NoError(t, err)
		require.Equal(t, speech, buf)
		p.publishQuiet(1600, 2400)
		require.EqualValues(t, 800, p.end, "let queued words play first")
		time.Sleep(200 * time.Millisecond)
		p.publishQuiet(2400, 40000)
		n, err := p.Read(buf)
		require.NoError(t, err)
		require.Equal(t, 400, n)
		require.Equal(t, quiet[:n], buf[:n])
		p.publishQuiet(40000, 40800)
		p.publishRange(40800, int64(len(data)))
		p.finish()
		remaining, err := io.ReadAll(p)
		require.NoError(t, err)
		require.True(t, bytes.HasPrefix(remaining, speech), "the next word plays without extra silence")
	})
}

func TestTerminalTranslationLiveSpeechBypassesBurstOfQuietPackets(t *testing.T) {
	s := newTerminalTranslationSessionFixture()
	opts := terminalTranslationFixtureOptions(s)
	opts.Listen = true
	// Hold the player until both words have arrived.
	release := make(chan struct{})
	var played []byte
	opts.Play = func(ctx context.Context, reader io.ReadCloser, _, _ int, _ func(time.Duration)) error {
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		var err error
		played, err = io.ReadAll(reader)
		return err
	}
	first := bytes.Repeat([]byte{0, 5}, 2400)
	last := bytes.Repeat([]byte{0, 9}, 2400)
	s.emit(terminalTranslationFixtureAudio(first))
	for range 4 {
		s.emit(terminalTranslationFixtureAudio(make([]byte, 9600)))
	}
	s.emit(terminalTranslationFixtureAudio(last))
	s.emit(audiolive.Event{Type: "session.output_transcript.delta", Delta: "Both words"})
	s.emit(audiolive.Event{Type: "session.closed"})
	var once sync.Once
	got := runTerminalTranslation(terminalTranslationTestContext(t), nil, opts, func(state terminalTranslationUpdate) {
		if state.Translation != "" {
			once.Do(func() { close(release) })
		}
	})
	t.Cleanup(func() { require.NoError(t, got.Close()) })
	require.NoError(t, got.Err)
	require.Empty(t, got.Warning)
	require.True(t, bytes.HasPrefix(played, first))
	require.Equal(t, len(first)+12000, bytes.Index(played, last), "limit queued silence to 250 ms")
	require.Equal(t, bytes.Join([][]byte{first, make([]byte, 38400), last}, nil), terminalTranslationReadFile(t, got.AudioPath))
}
