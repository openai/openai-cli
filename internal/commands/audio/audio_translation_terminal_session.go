package audio

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	clioutput "github.com/openai/openai-cli/internal/output"
)

type terminalTranslationOptions struct {
	Config         audiolive.Config
	Device         string
	File           *os.File
	Listen         bool
	Connect        func(context.Context, audiolive.Config) (audiolive.Session, error)
	Capture        func(context.Context, string, func([]byte) error) error
	Play           func(context.Context, io.ReadCloser, int, int, func(time.Duration)) error
	DrainTimeout   time.Duration
	AppendTimeout  time.Duration
	MeasureTiming  bool
	TranscriptOnly io.Writer // Collect translated text privately instead of staging a playable recording.
}

// Caption fields are bounded display tails. The result's files retain complete captions.
type terminalTranslationUpdate struct {
	State                     string
	Original, Translation     string
	AudioBytes                int64
	SampleRate, Channels      int
	Tokens                    int64
	InputTokens, OutputTokens *int64
	Latency                   time.Duration
	HasLatency                bool
	Peaks                     []float64
	SilenceOnly               bool
	Warning                   string
}

// AudioPath contains signed little-endian PCM16 without a WAV header.
// Ownership transfers to the caller only after every worker and writer has stopped.
type terminalTranslationResult struct {
	Directory, AudioPath, OriginalPath, TranslationPath string
	SampleRate, Channels                                int
	AudioBytes                                          int64
	ReplayStart, SoundEnd                               time.Duration
	Complete                                            bool
	SpeechAfterStop                                     bool
	FirstSoundAfterStop                                 bool
	Err                                                 error
	Warning                                             string
	Timing                                              *terminalTranslationTiming
	stage                                               *terminalTranslationStage
}

// Close removes only this recording's files. It never recursively removes a directory.
func (r *terminalTranslationResult) Close() error {
	if r.stage == nil {
		return nil
	}
	return r.stage.close()
}

type terminalTranslationStage struct {
	directory  string
	root       *os.Root
	files      []*os.File
	names      []string
	identities []os.FileInfo
	sealed     []os.FileInfo
	finished   bool
	finishErr  error
	once       sync.Once
	err        error
}

func newTerminalTranslationStage() (*terminalTranslationStage, error) {
	directory, err := terminalTranslationDirectory("", "openai-translation-")
	if err != nil {
		return nil, err
	}
	s := &terminalTranslationStage{directory: directory}
	s.root, err = os.OpenRoot(directory)
	if err != nil {
		_ = os.Remove(directory)
		return nil, err
	}
	for _, name := range []string{"translation.pcm", "original.txt", "translation.txt", "input-fragments"} {
		file, err := clioutput.CreatePrivateDownloadFile(s.root, name)
		if err != nil {
			_ = s.finish()
			_ = s.close()
			return nil, err
		}
		s.names = append(s.names, name)
		s.files = append(s.files, file)
		info, err := file.Stat()
		s.identities = append(s.identities, info)
		if err != nil {
			_ = s.close()
			return nil, err
		}
	}
	return s, nil
}

func (s *terminalTranslationStage) finish() error {
	if s.finished {
		return s.finishErr
	}
	s.finished = true
	for _, file := range s.files {
		s.finishErr = errors.Join(s.finishErr, file.Sync())
		info, err := file.Stat()
		s.finishErr = errors.Join(s.finishErr, err)
		s.sealed = append(s.sealed, info)
	}
	return s.finishErr
}

// reader pins export to the descriptor written by this session. A replaced name,
// symlink, or FIFO cannot redirect it. The caller must finish reading before Close.
func (s *terminalTranslationStage) reader(name string) (*io.SectionReader, error) {
	if !s.finished {
		return nil, audioFailure("Translation files are not ready to save.", s.finishErr)
	}
	for i, candidate := range s.names {
		if candidate != name {
			continue
		}
		info, err := s.files[i].Stat()
		if err != nil {
			return nil, audioFailure("Could not read the retained translation file.", err)
		}
		sealed := s.sealed[i]
		if sealed == nil || !info.Mode().IsRegular() || info.Size() != sealed.Size() || !info.ModTime().Equal(sealed.ModTime()) {
			return nil, audioFailure("The retained translation file changed. Stop before saving another recording.", nil)
		}
		return io.NewSectionReader(s.files[i], 0, info.Size()), nil
	}
	return nil, audioFailure("The requested translation file is unavailable.", nil)
}

func (s *terminalTranslationStage) close() error {
	s.once.Do(func() {
		for _, file := range s.files {
			s.err = errors.Join(s.err, file.Close())
		}
		for i, name := range s.names {
			info, err := s.root.Lstat(name)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil || s.identities[i] == nil || !info.Mode().IsRegular() || !os.SameFile(info, s.identities[i]) {
				s.err = errors.Join(s.err, err, errors.New("temporary file identity changed"))
				continue
			}
			if err := s.root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				s.err = errors.Join(s.err, err)
			}
		}
		info, statErr := s.root.Stat(".")
		pathInfo, pathErr := os.Lstat(s.directory)
		s.err = errors.Join(s.err, s.root.Close())
		if statErr == nil && pathErr == nil && os.SameFile(info, pathInfo) {
			s.err = errors.Join(s.err, os.Remove(s.directory))
		} else if !errors.Is(pathErr, os.ErrNotExist) {
			s.err = errors.Join(s.err, statErr, pathErr, errors.New("temporary directory identity changed"))
		}
		if s.err != nil {
			s.err = audioFailure("Could not remove the temporary translation files. Check temporary-folder access.", s.err)
		}
	})
	return s.err
}

type terminalTranslationReceived struct {
	event      audiolive.Event
	err        error
	receivedAt time.Time
}

type terminalTranslationCaptured struct {
	err, appendErr error
}

// Microphone Stop releases capture and lets the final translation play.
// File Stop also cancels playback. Injected helpers must honor cancellation
// and join their children before returning. notify runs serially and must return promptly.
func runTerminalTranslation(ctx context.Context, stop <-chan struct{}, options terminalTranslationOptions, notify func(terminalTranslationUpdate)) (result terminalTranslationResult) {
	if ctx.Err() != nil {
		result.Err = ctx.Err()
		return result
	}
	select {
	case <-stop:
		return result
	default:
	}
	if options.MeasureTiming {
		result.Timing = &terminalTranslationTiming{start: time.Now()}
	}
	timing := result.Timing
	update := terminalTranslationUpdate{State: "connecting"}
	var wave audiomedia.PCM16Envelope
	var lastSound, trimmedBytes int64
	var microphoneStopped bool
	var stopRequested time.Time
	const audioInterval = 50 * time.Millisecond
	const captionInterval = 16 * time.Millisecond
	var lastUpdate time.Time
	var refreshTimer *time.Timer
	var refresh <-chan time.Time
	var scheduledInterval time.Duration
	captionPending := false
	dirty := false
	publish := func() {
		if refresh != nil {
			refreshTimer.Stop()
			refresh = nil
		}
		dirty, captionPending = false, false
		if notify != nil && ctx.Err() == nil {
			// Leave the waveform still while the mic is off. Publish the
			// retained waveform once late audio and the final duration agree.
			if update.State != "finalizing" {
				update.Peaks = wave.Peaks()
			}
			if trimmedBytes > 0 {
				// The envelope bins cover equal intervals of the original stream.
				fraction := float64(update.AudioBytes) / float64(update.AudioBytes+trimmedBytes)
				update.Peaks = update.Peaks[:int(math.Ceil(fraction*float64(len(update.Peaks))))]
			}
			lastUpdate = time.Now()
			notify(update)
		}
	}
	// A caption can advance a pending waveform refresh. Later events in the
	// same burst share its deadline, so continuous audio cannot postpone text.
	queueUpdate := func() {
		if !dirty || notify == nil {
			return
		}
		interval := audioInterval
		if captionPending {
			interval = captionInterval
		}
		if refresh != nil && scheduledInterval <= interval {
			return
		}
		remaining := interval - time.Since(lastUpdate)
		if remaining <= 0 {
			publish()
			return
		}
		if refreshTimer == nil {
			refreshTimer = time.NewTimer(remaining)
		} else {
			refreshTimer.Reset(remaining)
		}
		refresh, scheduledInterval = refreshTimer.C, interval
	}
	publish()
	captureAudio, source := options.Capture, options.Device
	if options.File != nil {
		captureAudio = func(ctx context.Context, _ string, onChunk func([]byte) error) error {
			return audiomedia.CaptureFilePCM(ctx, options.File, onChunk)
		}
	}
	if options.Connect == nil || captureAudio == nil || (options.Listen && options.Play == nil) {
		result.Err = audioFailure("Live translation cannot start because an audio helper is missing.", nil)
		return result
	}
	if options.DrainTimeout <= 0 {
		options.DrainTimeout = 15 * time.Second
	}
	if options.AppendTimeout <= 0 {
		options.AppendTimeout = 5 * time.Second
	}
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	// Stop must also interrupt opening. Join the opener before returning ownership.
	opened := make(chan struct{})
	var session audiolive.Session
	var openErr error
	go func() {
		session, openErr = options.Connect(work, options.Config)
		close(opened)
	}()
	select {
	case <-opened:
	case <-stop:
		cancel()
		<-opened
	case <-ctx.Done():
		cancel()
		<-opened
	}
	if timing != nil {
		timing.setupEnd = time.Now()
	}
	if session != nil {
		defer session.Abort()
	}
	if work.Err() != nil {
		result.Err = ctx.Err() // An explicit Stop during opening is not an error.
		return result
	}
	select {
	case <-stop:
		return result
	default:
	}
	if openErr != nil || session == nil {
		result.Err = terminalTranslationFailure("Could not start live translation. Check the API connection and try again.", openErr)
		return result
	}
	if timing != nil {
		timing.setupSucceeded = true
	}
	var stage *terminalTranslationStage
	var original *terminalInputCaptions
	if options.TranscriptOnly == nil {
		var err error
		stage, err = newTerminalTranslationStage()
		if err != nil {
			result.Err = audioFailure("Could not prepare translation files. Check temporary-folder access.", err)
			return result
		}
		result.stage, result.Directory = stage, stage.directory
		result.AudioPath = filepath.Join(stage.directory, stage.names[0])
		result.OriginalPath = filepath.Join(stage.directory, stage.names[1])
		result.TranslationPath = filepath.Join(stage.directory, stage.names[2])
		original = newTerminalInputCaptions(stage.files[3])
	}
	var sawInputCaption, sawOutputCaption bool

	captureCtx, cancelCapture := context.WithCancel(work)
	defer cancelCapture()
	captured := make(chan terminalTranslationCaptured, 1)
	captureReady := make(chan struct{})
	go func() {
		var appendErr error
		var marker terminalTranslationSignalMarker
		started := false
		if timing != nil {
			timing.captureStart = time.Now()
		}
		err := captureAudio(captureCtx, source, func(data []byte) error {
			if appendErr != nil {
				return appendErr
			}
			if len(data)%2 != 0 {
				appendErr = audioFailure("The audio source returned an incomplete PCM16 sample.", nil)
				return appendErr
			}
			if len(data) == 0 {
				return nil
			}
			signalFrame := false
			if timing != nil {
				ready := time.Now()
				timing.input.recordFrame(ready)
				if timing.firstCaptureFrame.IsZero() {
					timing.firstCaptureFrame = ready
				}
				if !marker.found {
					marker.scan(data)
					if marker.found {
						signalFrame = true
						timing.inputSignalFrame = ready
						timing.inputSignalOffset = terminalTranslationDuration(marker.bytes, 24000, 1)
					}
				}
			}
			if !started {
				started = true
				close(captureReady)
			}
			// Capture cancellation permits its final complete samples to reach Append.
			appendCtx, cancelAppend := context.WithTimeout(work, options.AppendTimeout)
			var writeStart time.Time
			if timing != nil {
				writeStart = time.Now()
				if signalFrame {
					timing.inputWriteStart = writeStart
				}
			}
			appendErr = session.Append(appendCtx, data)
			if timing != nil {
				writeEnd := time.Now()
				timing.input.recordWrite(writeStart, writeEnd)
				if signalFrame && appendErr == nil {
					timing.inputWriteComplete = writeEnd
				}
			}
			cancelAppend()
			return appendErr
		})
		if timing != nil {
			timing.captureEnd = time.Now()
		}
		captured <- terminalTranslationCaptured{err: err, appendErr: appendErr}
	}()
	received := make(chan terminalTranslationReceived, 1)
	receiverDone := make(chan struct{})
	go func() {
		defer close(receiverDone)
		for {
			event, err := session.Receive(work)
			item := terminalTranslationReceived{event: event, err: err, receivedAt: time.Now()}
			if timing != nil && err == nil && timing.translated.at.IsZero() && event.Type == "session.output_transcript.delta" && strings.TrimSpace(event.Delta) != "" {
				item.receivedAt = timing.input.stop()
				timing.translated = terminalTranslationTimedEvent(item)
			}
			select {
			case received <- item:
			case <-work.Done():
				return
			}
			if err != nil || event.Type == "session.closed" || event.Type == "error" {
				return
			}
		}
	}()
	var finishing <-chan error
	var finishDone chan error
	var playback *terminalTranslationPCMReader
	var playing <-chan error
	var playDone chan error
	var cancelPlayback context.CancelFunc
	var drainingPlayback bool
	var stoppedDuringPlayback bool
	var deadline <-chan time.Time
	var timer *time.Timer
	stopping, closed, captureJoined := false, false, false
	// A clean session close can acknowledge only part of a stopped recording.
	fileComplete := options.File == nil
	listen := options.Listen
	setError := func(message string, err error) {
		result.Err = errors.Join(result.Err, terminalTranslationFailure(message, err))
	}
	stopCapture := func() {
		if stopping {
			return
		}
		stopping = true
		timer = time.NewTimer(options.DrainTimeout)
		deadline = timer.C
		update.State = "stopping"
		cancelCapture()
		publish()
	}
	stopPlayback := func() {
		listen = false
		if playback != nil {
			cancelPlayback()
			_ = playback.Close()
		}
	}
	disablePlayback := func(message string) {
		if update.Warning == "" {
			update.Warning = message
			dirty = true
		}
		stopPlayback()
	}
	// One exit owns every worker. No caller can save or remove unfinished files.
	defer func() {
		if timer != nil {
			timer.Stop()
		}
		if refreshTimer != nil {
			refreshTimer.Stop()
		}
		cancelCapture()
		cancel()
		session.Abort()
		if !captureJoined {
			<-captured
		}
		<-receiverDone
		if finishing != nil {
			<-finishDone
		}
		if playing != nil {
			stopPlayback()
			<-playDone
		}
		if stage == nil {
			result.Complete = closed && fileComplete && result.Err == nil
			return
		}
		if err := original.writeTo(ctx, stage.files[1]); err != nil {
			setError("Could not finish the original transcript.", err)
		}
		// Only shorten the microphone recording after the player has released it.
		// Keep every interior pause and all speech received during shutdown.
		if microphoneStopped && result.Err == nil && ctx.Err() == nil {
			end := translationRecordingEnd(update, lastSound)
			if end < update.AudioBytes {
				if err := stage.files[0].Truncate(end); err != nil {
					setError("Could not remove trailing silence from the translation.", err)
				} else {
					trimmedBytes, update.AudioBytes = update.AudioBytes-end, end
				}
			}
		}
		if err := stage.finish(); err != nil {
			setError("Could not finish writing the translation files.", err)
		}
		result.AudioBytes, result.SampleRate, result.Channels = update.AudioBytes, update.SampleRate, update.Channels
		if options.File == nil && lastSound > 0 {
			frame := int64(update.Channels * 2)
			result.SoundEnd = terminalTranslationDuration((lastSound+frame-1)/frame*frame, update.SampleRate, update.Channels)
		}
		result.Warning = update.Warning
		result.Complete = closed && fileComplete && result.Err == nil
		update.State = "failed"
		if result.Complete {
			update.State = "complete"
		} else if result.Err == nil {
			update.State = "stopped"
		}
		publish()
	}()

	update.State = "opening capture"
	publish()
	captureStarted := captureReady
	for {
		select {
		case <-ctx.Done():
			result.Err = errors.Join(result.Err, ctx.Err())
			return result
		case <-stop:
			stopRequested = time.Now()
			if timing != nil {
				timing.stopRequested = stopRequested
			}
			stop = nil
			microphoneStopped = options.File == nil && !stopping
			stopCapture()
			if !microphoneStopped {
				stoppedDuringPlayback = listen
				stopPlayback()
			}
		case <-captureStarted:
			captureStarted = nil
			if !stopping {
				update.State = "listening"
				publish()
			}
		case <-deadline:
			if drainingPlayback {
				disablePlayback("Playback stalled. Check your sound output and replay the translation.")
				return result
			}
			setError("Translation did not finish before the stop timeout.", context.DeadlineExceeded)
			return result
		case capture := <-captured:
			captureJoined = true
			fileComplete = options.File == nil || capture.err == nil
			captured = nil
			if capture.appendErr != nil {
				setError("Could not send input audio.", capture.appendErr)
				return result
			}
			if capture.err != nil && !(stopping && errors.Is(capture.err, context.Canceled)) {
				message := "Microphone capture stopped. Check microphone access and the selected device."
				if options.File != nil {
					message = "Could not finish reading the audio file. Check its format and permissions."
				}
				setError(message, capture.err)
			}
			stopCapture()
			if err := ctx.Err(); err != nil {
				result.Err = errors.Join(result.Err, err)
				return result
			}
			if microphoneStopped {
				update.State = "finalizing"
				publish()
			}
			finishDone = make(chan error, 1)
			finishing = finishDone
			go func() { finishDone <- session.FinishInput(work) }()
		case err := <-finishing:
			finishing = nil
			if err != nil {
				setError("Could not finish sending input audio.", err)
				return result
			}
		case item := <-received:
			if item.err != nil {
				setError("The translation connection stopped before completion.", item.err)
				return result
			}
			event := item.event
			if options.TranscriptOnly != nil {
				switch event.Type {
				case "session.output_transcript.delta":
					if _, err := io.WriteString(options.TranscriptOnly, event.Delta); err != nil {
						setError("Could not collect translated text.", err)
						return result
					}
					continue
				case "session.closed", "error":
					// Both modes require a clean end after the entire file.
				default:
					continue
				}
			}
			dirty = true
			firstCaption := false
			if event.Tokens > 0 {
				update.Tokens = event.Tokens
			}
			if event.InputTokens != nil {
				update.InputTokens = event.InputTokens
			}
			if event.OutputTokens != nil {
				update.OutputTokens = event.OutputTokens
			}
			switch event.Type {
			case "error":
				setError("The service stopped translation.", audiolive.Failure(event.Message))
				return result
			case "session.closed":
				if options.File != nil && !captureJoined && !stopping {
					setError("Translation ended before the entire audio file was sent.", nil)
					return result
				}
				closed = true
				received = nil
				stopCapture()
			case "session.input_transcript.delta", "session.input_transcript.completed":
				tail, fragment, err := original.receive(event)
				if err != nil {
					setError("Could not save the original transcript.", err)
					return result
				}
				captionPending = captionPending || tail != update.Original
				update.Original = tail
				if !sawInputCaption && strings.TrimSpace(fragment) != "" {
					sawInputCaption = true
					if timing != nil {
						timing.original = terminalTranslationTimedEvent(item)
					}
					firstCaption = true
				}
			case "session.output_transcript.delta":
				if err := terminalTranslationCopy(work, stage.files[2], strings.NewReader(event.Delta)); err != nil {
					setError("Could not save translation captions.", err)
					return result
				}
				captionPending = captionPending || event.Delta != ""
				update.Translation = terminalTranslationTail(update.Translation, event.Delta)
				if !sawOutputCaption && strings.TrimSpace(event.Delta) != "" {
					sawOutputCaption = true
					firstCaption = true
				}
			case "session.output_audio.delta":
				rate, channels, err := terminalTranslationAudioMetadata(event, update)
				if err != nil {
					setError("The service returned unsupported or inconsistent PCM16 audio.", err)
					return result
				}
				counter := &terminalTranslationCount{}
				if (timing != nil && timing.firstSignal.at.IsZero()) || (stoppedDuringPlayback && !result.SpeechAfterStop) {
					counter.marker = &terminalTranslationSignalMarker{}
				}
				if err := terminalTranslationCopy(work, counter, base64.NewDecoder(base64.StdEncoding, strings.NewReader(event.Delta))); err != nil || counter.bytes%int64(channels*2) != 0 {
					setError("The service returned incomplete audio.", err)
					return result
				}
				if counter.bytes == 0 {
					queueUpdate()
					continue
				}
				if timing != nil {
					if timing.firstPCM.at.IsZero() {
						timing.firstPCM = terminalTranslationTimedEvent(item)
						timing.rate, timing.channels = rate, channels
					}
					if marker := counter.marker; timing.firstSignal.at.IsZero() && marker != nil && marker.found {
						timing.firstSignal = terminalTranslationTimedEvent(item)
						timing.outputSignalOffset = terminalTranslationDuration(update.AudioBytes+marker.bytes, rate, channels)
					}
				}
				update.SampleRate, update.Channels = rate, channels
				start := update.AudioBytes
				if counter.lastSound > 0 {
					if options.File == nil && lastSound == 0 {
						result.FirstSoundAfterStop = microphoneStopped && item.receivedAt.After(stopRequested)
						// The service can send silence while it processes the first
						// phrase. Keep the original timeline for saving and seeking.
						onset := terminalTranslationDuration(start+counter.firstSound-2, rate, channels)
						if onset >= time.Second {
							result.ReplayStart = onset - 100*time.Millisecond
						}
					}
					lastSound = start + counter.lastSound
				}
				update.SilenceOnly = lastSound == 0
				if listen && playback == nil && (!microphoneStopped || counter.lastSound > 0) {
					playback = newTerminalTranslationPCMReader(stage.files[0], rate, channels)
					playCtx, stopPlayback := context.WithCancel(work)
					cancelPlayback = stopPlayback
					playDone = make(chan error, 1)
					playing = playDone
					go func() {
						var source io.ReadCloser = playback
						var report func(time.Duration)
						if timing != nil {
							timed := &timedTranslationPlayerInput{ReadCloser: playback, timing: timing, rate: rate, channels: channels}
							source, report = timed, timed.progress
						}
						err := options.Play(playCtx, source, rate, channels, report)
						if timing != nil {
							timing.playerEnded = time.Now()
						}
						_ = playback.Close()
						playDone <- err
					}()
				}
				writer := terminalTranslationAudioWriter{file: stage.files[0], update: &update, wave: &wave}
				if err := terminalTranslationCopy(work, &writer, base64.NewDecoder(base64.StdEncoding, strings.NewReader(event.Delta))); err != nil {
					setError("Could not save translated audio.", err)
					return result
				}
				if listen && playback != nil {
					end := update.AudioBytes
					if options.File == nil {
						start, end = counter.liveRange(update, lastSound, microphoneStopped)
					}
					if end <= start && !stopping && options.File == nil && counter.lastSound == 0 {
						playback.publishQuiet(start, update.AudioBytes)
					} else {
						playback.publishRange(start, end)
					}
				}
				if stoppedDuringPlayback && counter.marker != nil && counter.marker.found {
					result.SpeechAfterStop = true
				}
			}
			if firstCaption {
				publish()
			}
		case err := <-playing:
			playing = nil
			if listen && (!playback.drained() || err != nil) {
				disablePlayback("Live playback stopped. Recording continues; play the saved audio after stopping.")
			}
		case <-refresh:
			publish()
		}
		queueUpdate()
		if closed && captureJoined && finishing == nil {
			if playing == nil || !listen {
				return result
			}
			if !drainingPlayback {
				drainingPlayback = true
				queuedThrough := playback.finish()
				// Give the player its remaining audio time, plus the normal stall allowance.
				timer.Reset(time.Until(queuedThrough.Add(options.DrainTimeout)))
			}
		}
	}
}

func terminalTranslationFailure(message string, err error) error {
	var safe audiolive.Failure
	if errors.As(err, &safe) && safe != "" {
		message = safe.Error()
	}
	return audioFailure(message, err)
}

func terminalTranslationAudioMetadata(event audiolive.Event, update terminalTranslationUpdate) (int, int, error) {
	rate, channels := event.SampleRate, event.Channels
	if rate == 0 {
		rate = 24000
	}
	if channels == 0 {
		channels = 1
	}
	if (event.Format != "" && event.Format != "pcm16") || rate < 1 || channels < 1 || channels > 65535/2 || uint64(rate) > uint64(^uint32(0))/uint64(channels*2) || (update.AudioBytes > 0 && (update.SampleRate != rate || update.Channels != channels)) {
		return 0, 0, errors.New("invalid PCM16 metadata")
	}
	return rate, channels, nil
}

func terminalTranslationCopy(ctx context.Context, dst io.Writer, src io.Reader) error {
	buffer := make([]byte, 32*1024)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := src.Read(buffer)
		if n > 0 {
			written, writeErr := dst.Write(buffer[:n])
			if writeErr != nil {
				return writeErr
			}
			if written != n {
				return io.ErrShortWrite
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

type terminalTranslationCount struct {
	bytes, firstSound, lastSound int64
	low                          byte
	marker                       *terminalTranslationSignalMarker
}

func (w *terminalTranslationCount) Write(data []byte) (int, error) {
	// Use a much lower threshold than the speech indicator (about -60 dBFS).
	// The decoder can split a sample across writes.
	for _, b := range data {
		w.bytes++
		if w.bytes%2 != 0 {
			w.low = b
			continue
		}
		if sample := int16(uint16(w.low) | uint16(b)<<8); sample > 32 || sample < -32 {
			if w.firstSound == 0 {
				w.firstSound = w.bytes
			}
			w.lastSound = w.bytes
		}
	}
	if w.marker != nil {
		w.marker.scan(data)
	}
	return len(data), nil
}

// Keep the complete timeline on disk. Limit live silence before it reaches
// the player so a late word never sits behind seconds of queued silence.
func (w *terminalTranslationCount) liveRange(update terminalTranslationUpdate, lastSound int64, stopped bool) (int64, int64) {
	start := update.AudioBytes - w.bytes
	frame := int64(2 * update.Channels)
	rate := int64(update.SampleRate)
	if w.firstSound > 0 && (stopped || w.firstSound > rate/4*frame) {
		// Keep a short lead-in for quiet consonants.
		start += max(0, (w.firstSound-1)/frame-rate/10) * frame
	}
	end := ((lastSound+frame-1)/frame + rate/4) * frame
	return start, min(update.AudioBytes, end)
}

// Ignore short rests. Leave a quarter second for soft consonants and fades.
func translationRecordingEnd(update terminalTranslationUpdate, lastSound int64) int64 {
	if lastSound == 0 || update.SampleRate <= 0 || update.Channels <= 0 {
		return update.AudioBytes
	}
	frame := int64(2 * update.Channels)
	end := (lastSound + frame - 1) / frame * frame
	if update.AudioBytes-end < int64(update.SampleRate)*frame {
		return update.AudioBytes
	}
	return end + int64(update.SampleRate/4)*frame
}

type terminalTranslationAudioWriter struct {
	file   *os.File
	update *terminalTranslationUpdate
	wave   *audiomedia.PCM16Envelope
}

func (w *terminalTranslationAudioWriter) Write(data []byte) (int, error) {
	n, err := w.file.Write(data)
	w.update.AudioBytes += int64(n)
	w.wave.Add(data[:n], w.update.Channels)
	return n, err
}

func terminalTranslationTail(previous, delta string) string {
	const limit = 4096
	if len(delta) >= limit {
		previous, delta = "", delta[len(delta)-limit:]
	} else if len(previous)+len(delta) <= limit {
		return previous + delta
	} else {
		previous = previous[len(previous)+len(delta)-limit:]
	}
	tail := previous + delta
	for len(tail) > 0 && !utf8.RuneStart(tail[0]) {
		tail = tail[1:]
	}
	return "…" + strings.Clone(tail)
}
