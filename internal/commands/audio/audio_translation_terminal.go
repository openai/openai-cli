package audio

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/audiolive"
	"github.com/openai/openai-cli/internal/audiomedia"
	"github.com/openai/openai-cli/internal/modeldefaults"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

type terminalTranslationTick struct{}

type terminalTranslationUpdateReady struct{ session <-chan struct{} }

// The UI wakes for one current snapshot. Slow terminal output cannot block capture
// or accumulate transcript messages. Complete captions stay in owned files.
type terminalTranslationModel struct {
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	options                                    terminalTranslationOptions
	microphone                                 *translationMicrophoneCapture
	speakerCheck                               *translationSpeakerCheck
	outputName                                 string
	lookupOutput                               func(context.Context) string
	refreshOutput                              chan struct{}
	form                                       terminalTranslationForm
	history                                    *terminalTranslationHistory
	timingLines                                []string
	originalReady, translationReady            time.Time
	transcript                                 *translationTranscript
	translateText                              terminalTextTranslator
	cancelRun, cancelReplay                    context.CancelFunc
	replayDone                                 chan struct{}
	replayErr                                  error
	replayPosition                             atomic.Int64
	seekPosition                               time.Duration
	seekToStart                                bool
	folder                                     string
	width, height                              int
	color, dark                                bool
	colorProfile                               colorprofile.Profile
	expanded                                   bool
	showKeys                                   bool
	retrySetup                                 bool
	started, finished, stopping, saving, saved bool
	state                                      terminalTranslationUpdate
	languageSample, languageGuess              string
	languageGuessPending                       bool
	note, savedPath                            string
	lastErr                                    error
	exitCode                                   int
	stop                                       chan struct{}
	savePending, replayPending, backAfterStop  bool
	backAfterReplay                            bool
	done, saveDone                             chan struct{}
	updateReady                                chan struct{}
	workers                                    sync.WaitGroup
	mu                                         sync.Mutex
	latest                                     terminalTranslationUpdate
	result                                     terminalTranslationResult
	savePath                                   string
	saveErr                                    error
	validateCapture                            func(string) error
	validatePlayback                           func() error
}

func newTerminalTranslationModel(ctx context.Context, cancel context.CancelFunc, command *cli.Command, connect func(context.Context, audiolive.Config) (audiolive.Session, error), translateText terminalTextTranslator) *terminalTranslationModel {
	workingDir, _ := os.Getwd()
	m := &terminalTranslationModel{
		ctx: ctx, cancel: cancel, folder: command.String("output-dir"),
		form: terminalTranslationForm{textModel: modeldefaults.TranslationText, path: command.String("file"), workingDir: workingDir}, translateText: translateText,
		options: terminalTranslationOptions{
			Config: audiolive.Config{Language: command.String("target-language"), NoiseReduction: command.Bool("noise-reduction"), Model: modeldefaults.Translation, TranscriptionModel: modeldefaults.TranslationTranscript},
			Device: command.String("input-device"), Listen: !command.Bool("no-playback"), MeasureTiming: command.Bool("timing"),
			Connect: connect, Capture: audiomedia.CapturePCM, Play: audiomedia.PlayPCMWithProgress,
		},
		validateCapture: audiomedia.ValidateCapture, validatePlayback: audiomedia.ValidatePlayback,
		lookupOutput: audiomedia.DefaultOutputName, refreshOutput: make(chan struct{}, 1),
	}
	if m.form.path != "" {
		m.form.source = translationFile
	}
	m.focusSetupAction()
	return m
}
func (m *terminalTranslationModel) Init() tea.Cmd             { return m.readOutputName(0) }
func (m *terminalTranslationModel) audioGeometry() (int, int) { return m.width, m.height }
func (m *terminalTranslationModel) audioUsesColor() bool      { return m.color }
func terminalTranslationPoll() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return terminalTranslationTick{} })
}

func (m *terminalTranslationModel) waitForTranslationUpdate() tea.Cmd {
	ctx, ready, done := m.ctx, m.updateReady, m.done
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-ready:
		case <-done:
		}
		return terminalTranslationUpdateReady{session: done}
	}
}

func (m *terminalTranslationModel) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := message.(type) {
	case translationOutputName:
		m.outputName = string(msg)
		return m, m.readOutputName(15 * time.Second)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.reflowTranslation()
	case tea.BackgroundColorMsg:
		m.dark = msg.IsDark()
	case translationHistoryLoaded:
		if m.history != nil && m.history == msg.history {
			m.history.cancelLoad()
			m.history.loading = false
			m.history.list = msg.list
			if msg.err != nil {
				m.history.note = "Could not read saved translations. Check the save folder."
			} else if m.saved {
				id := filepath.Base(m.savedPath)
				m.history.choice = max(0, slices.IndexFunc(msg.list.Items, func(item translationHistoryItem) bool { return item.ID == id }))
			}
		}
	case translationPathMatches:
		m.applyPathMatches(msg)
	case translationLanguageGuessMsg:
		if m.started && msg.session == m.done {
			m.languageGuessPending = false
			if translationLanguageSample(m.state.Original) == m.languageSample {
				m.languageGuess = msg.language
			}
			return m, m.queueTranslationLanguageGuess()
		}
	case terminalTranslationUpdateReady:
		if msg.session != m.done {
			return m, nil
		}
		if m.started && !m.finished {
			m.mu.Lock()
			m.state = m.latest
			m.markCaptionsReady()
			m.mu.Unlock()
			select {
			case <-m.done:
				// done publishes the final snapshot and sealed artifacts together.
				m.mu.Lock()
				m.state = m.latest
				m.markCaptionsReady()
				m.mu.Unlock()
				m.finished = true
				if timing := m.result.Timing; timing != nil {
					timing.originalReady, timing.translationReady = m.originalReady, m.translationReady
					m.timingLines = timing.lines()
				}
				m.cancelRun()
				if m.backAfterStop {
					m.backAfterStop = false
					m.backToSetup()
					return m, nil
				}
				m.lastErr = m.result.Err
				if m.stopping && errors.Is(m.lastErr, context.Canceled) {
					m.lastErr = nil
				}
				if m.lastErr != nil {
					if !m.hasResult() && m.state.Translation == "" {
						// Keep the form editable when a failed request produced no output.
						failure := m.lastErr
						cleanupErr := m.resetSession()
						m.lastErr = errors.Join(failure, cleanupErr)
						m.retrySetup = cleanupErr == nil
					}
					m.note = m.lastErr.Error()
				} else if m.result.Complete && m.result.SpeechAfterStop && m.result.Warning == "" {
					m.note = translationReplayPrompt
				}
			default:
			}
		}
		guess := m.queueTranslationLanguageGuess()
		if m.started && !m.finished {
			return m, tea.Batch(m.waitForTranslationUpdate(), guess)
		}
		if m.finished && (m.savePending || m.replayPending) {
			save, replay := m.savePending, m.replayPending
			m.savePending, m.replayPending = false, false
			if save && m.hasResult() {
				m.startTranslationSave()
			}
			if replay && m.result.AudioBytes > 0 {
				return m, tea.Batch(guess, m.toggleTranslationPlayback())
			}
			if m.saving {
				return m, tea.Batch(guess, terminalTranslationPoll())
			}
		}
		return m, guess
	case terminalTranslationTick:
		if check := m.speakerCheck; check != nil && check.done != nil {
			select {
			case err := <-check.done:
				check.cancel()
				check.done = nil
				check.note = "No sound? Check your system sound output."
				if !m.options.Listen {
					check.note = "Live playback is off. Turn it on in Settings to hear translations."
				}
				if err != nil {
					check.note = translationReplayNotice(err)
				}
			default:
				return m, terminalTranslationPoll()
			}
		}
		m.collectCompletedSave()
		if m.replayDone != nil {
			select {
			case <-m.replayDone:
				m.cancelReplay()
				if m.history != nil {
					m.replayDone = nil
					if m.replayErr != nil && !errors.Is(m.replayErr, context.Canceled) {
						m.history.note = translationReplayNotice(m.replayErr)
					}
					if m.history.backAfterReplay {
						_ = m.closeTranslationHistoryRecording()
					}
					break
				}
				if m.backAfterReplay {
					m.replayDone, m.backAfterReplay = nil, false
					m.backToSetup()
					break
				}
				switch {
				case m.replayErr == nil:
					m.seekPosition = m.result.duration()
					m.seekToStart = false
				case errors.Is(m.replayErr, context.Canceled):
					duration := m.result.duration()
					m.seekPosition = m.translationPlayPosition(duration)
					// FFplay's last clock update can trail the audible end. Don't
					// offer Resume for a fraction of a second of device buffering.
					tail := audiomedia.PCMPlaybackTailFrames(m.result.SampleRate, m.result.Channels)
					if m.result.SoundEnd > 0 && m.seekPosition >= m.result.SoundEnd &&
						duration-m.seekPosition <= terminalTranslationDuration(2*tail, m.result.SampleRate, 1) {
						m.seekPosition = duration
					}
				default:
					// A failed device can advance its clock without delivering sound.
					// Retry from the position the user selected.
					m.lastErr = m.replayErr
					m.note = translationReplayNotice(m.replayErr)
				}
				m.replayDone = nil
			default:
			}
		}
		if m.saving || m.replayDone != nil {
			return m, terminalTranslationPoll()
		}
	case tea.PasteMsg:
		if m.history != nil || !m.translationUsable() {
			return m, nil
		}
		if m.canTypeFilePath() {
			return m, m.updateFileEntry(msg)
		}
		if m.form.editor != nil {
			return m, m.updateField(msg)
		}
	case tea.KeyPressMsg:
		key := msg.String()
		// Terminal protocols report Shift+letter as uppercase text or a modified key.
		// Editors below still receive the original message, including its exact case.
		if letter := strings.ToLower(strings.TrimPrefix(key, "shift+")); len(letter) == 1 && strings.Contains("hmpstnlq", letter) {
			key = letter
		}
		if m.speakerCheck != nil && key != "p" && key != "ctrl+l" {
			m.stopSpeakerCheck()
		}
		if msg.Text == "" && key == "ctrl+c" {
			m.exitCode = 130
			m.cancel()
			return m, tea.Quit
		}
		if m.backAfterReplay || m.backAfterStop {
			return m, nil
		}
		if msg.Text == "" && key == "ctrl+l" && m.width >= 40 && m.height >= 16 {
			m.expanded = !m.expanded
			m.reflowTranslation()
			return m, nil
		}
		if key == "f1" || (key == "?" && !m.shortcutKeyIsText()) {
			if m.translationUsable() {
				m.showKeys = !m.showKeys
				m.reflowTranslation()
			}
			return m, nil
		}
		if m.showKeys {
			m.showKeys = false
			m.reflowTranslation()
			if key == "esc" {
				return m, nil
			}
		}
		if m.transcript != nil {
			if !m.translationUsable() && key != "esc" {
				return m, nil
			}
			return m, m.transcriptKey(key)
		}
		if m.history != nil {
			return m, m.translationHistoryKey(key)
		}
		if (key == "ctrl+s" || key == "f2") && msg.Text == "" && !m.started && !m.form.settingsOpen && !m.form.languagesOpen && m.width >= 40 && m.height >= 16 {
			m.openSettings()
			return m, nil
		}
		if m.canTypeFilePath() && (m.form.editor != nil || m.fileEntryKey(msg)) {
			return m, m.updateFileEntry(msg)
		}
		if m.form.editor != nil {
			if !m.translationUsable() && key != "esc" {
				return m, nil
			}
			return m, m.updateField(msg)
		}
		if !m.started && (m.form.languagesOpen || m.form.settingsOpen) && key == "esc" {
			return m, m.setupKey(key)
		}
		if key == "h" && m.translationUsable() && !m.form.settingsOpen && !m.form.languagesOpen && (!m.started || m.finished) && !m.saving && m.replayDone == nil {
			return m, m.openTranslationHistory()
		}
		if m.microphoneFinishing() {
			// Only sealed recordings can be replayed or saved. Accept either
			// action immediately while the last translation is still in flight.
			switch key {
			case "s":
				if m.translationUsable() {
					m.savePending = !m.savePending
				}
			case "space", "p":
				if m.translationUsable() && m.state.AudioBytes > 0 {
					m.replayPending = !m.replayPending
				}
			case "esc":
				if !m.savePending {
					m.backAfterStop = true
					m.cancelRun()
				}
			case "q":
				if !m.savePending {
					return m, tea.Quit
				}
			}
			return m, nil
		}
		if key == "esc" || key == "q" {
			if m.started && !m.finished {
				m.stopCapture()
				return m, nil
			}
			if m.saving {
				return m, nil
			}
			if key == "esc" && m.finished {
				if m.replayDone != nil {
					m.backAfterReplay = true
					m.cancelReplay()
				} else {
					m.backToSetup()
				}
				return m, nil
			}
			return m, tea.Quit
		}
		if key == "space" && m.started && !m.finished {
			m.stopCapture()
			return m, nil
		}
		if key == "m" && m.started && !m.finished && !m.stopping && m.state.State == "listening" && m.microphone != nil {
			m.microphone.toggle()
			return m, nil
		}
		if m.width < 40 || m.height < 16 {
			return m, nil
		}
		if !m.started {
			return m, m.setupKey(key)
		}
		if key == "t" && m.finished && m.hasResult() {
			m.openTranscript(false)
			return m, nil
		}
		if (key == "left" || key == "right") && m.finished && m.result.AudioBytes > 0 && m.replayDone == nil {
			if m.note == translationReplayPrompt {
				m.note = ""
			}
			step := 500 * time.Millisecond
			if key == "left" {
				step = -step
			}
			m.seekPosition = max(0, min(m.seekPosition+step, m.result.duration()))
			m.seekToStart = m.seekPosition == 0
			return m, nil
		}
		if m.finished && m.result.AudioBytes > 0 {
			switch key {
			case "space", "enter", "p":
				return m, m.toggleTranslationPlayback()
			}
		}
		if m.finished && !m.saving && m.replayDone == nil && (key == "n" || (key == "enter" && !m.hasResult())) {
			m.backToSetup()
			return m, nil
		}
		if key == "s" && m.finished && !m.saving && !m.saved && m.hasResult() {
			m.startTranslationSave()
			return m, terminalTranslationPoll()
		}
	}
	return m, nil
}

func (m *terminalTranslationModel) microphoneFinishing() bool {
	return m.started && m.stopping && !m.finished && m.form.source == translationMicrophone
}

func (m *terminalTranslationModel) startTranslationSave() {
	// Saving a partial result must not hide a failed session or replay.
	if m.saveErr != nil && errors.Is(m.lastErr, m.saveErr) {
		m.lastErr, m.note = m.result.Err, ""
		if m.lastErr != nil {
			m.note = m.lastErr.Error()
		}
	}
	if m.note == translationReplayPrompt {
		m.note = ""
	}
	m.saving = true
	m.saveDone = make(chan struct{})
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer close(m.saveDone)
		m.savePath, m.saveErr = saveTerminalTranslation(m.ctx, m.result, m.folder)
	}()
}

func (m *terminalTranslationModel) collectCompletedSave() {
	if !m.saving {
		return
	}
	select {
	case <-m.saveDone:
		m.saving = false
		if m.saveErr != nil {
			m.note, m.lastErr = m.saveErr.Error(), m.saveErr
			return
		}
		m.saved, m.savedPath = true, m.savePath
	default:
	}
}

func (m *terminalTranslationModel) backToSetup() {
	if err := m.resetSession(); err != nil {
		m.lastErr, m.note = err, err.Error()
	}
}

func (m *terminalTranslationModel) resetSession() error {
	if err := m.result.Close(); err != nil {
		return err
	}
	m.started, m.finished, m.stopping, m.saved = false, false, false, false
	m.microphone = nil
	m.savePending, m.replayPending, m.backAfterStop = false, false, false
	// The shell receipt uses the last successful export across sessions.
	m.note, m.lastErr = "", nil
	m.result = terminalTranslationResult{}
	m.seekPosition, m.seekToStart = 0, false
	m.originalReady, m.translationReady = time.Time{}, time.Time{}
	m.state, m.latest = terminalTranslationUpdate{}, terminalTranslationUpdate{}
	m.languageSample, m.languageGuess, m.languageGuessPending = "", "", false
	m.retrySetup = false
	m.showKeys = false
	m.focusSetupAction()
	return nil
}

func (m *terminalTranslationModel) startTranslation() tea.Cmd {
	m.stopSpeakerCheck()
	if m.form.settingsOpen {
		m.closeSettings()
		if m.form.editor != nil {
			// Submit the suspended draft through the same path as Ctrl+G in its editor.
			key := tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl}
			if m.canTypeFilePath() {
				return m.updateFileEntry(key)
			}
			return m.updateField(key)
		}
		m.focusSetupAction()
	}
	if input := m.emptySetupInput(); input != "" {
		return m.openField(input)
	}
	var err error
	opts := m.options
	switch m.form.source {
	case translationText:
	case translationFile:
		path := m.form.path
		if m.form.pathEntered {
			path = expandTranslationPath(path)
		}
		opts.File, err = audiomedia.OpenCaptureFile(path)
	default:
		err = m.validateCapture(opts.Device)
	}
	if err == nil && m.form.source != translationText && opts.Listen {
		m.requestOutputName()
		err = m.validatePlayback()
		if err != nil {
			err = audioFailure("Playback requires FFplay. Turn Playback off in Settings or install FFplay.", err)
		}
	}
	if err != nil {
		if opts.File != nil {
			opts.File.Close()
		}
		m.note, m.lastErr = err.Error(), err
		m.retrySetup = true
		m.focusSetupAction()
		return nil
	}
	m.retrySetup = false
	m.note, m.lastErr = "", nil
	if m.form.source == translationMicrophone && opts.Capture != nil {
		m.microphone = &translationMicrophoneCapture{capture: opts.Capture}
		opts.Capture = m.microphone.run
	}
	m.timingLines = nil
	m.started = true
	m.state = terminalTranslationUpdate{State: "Connecting"}
	if m.form.source == translationText {
		m.state.State = "Translating"
	}
	m.latest = m.state
	m.stop = make(chan struct{})
	m.done = make(chan struct{})
	ready := make(chan struct{}, 1)
	m.updateReady = ready
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancelRun = cancel
	m.workers.Add(1)
	go func() {
		defer m.workers.Done()
		defer close(m.done)
		if opts.File != nil {
			defer opts.File.Close()
		}
		warmDetector := sync.OnceFunc(func() {
			m.workers.Go(func() {
				if ctx.Err() == nil {
					_, _ = translationLanguageDetector()
				}
			})
		})
		update := func(state terminalTranslationUpdate) {
			if state.State == "opening capture" {
				warmDetector()
			}
			m.mu.Lock()
			m.latest = state
			m.mu.Unlock()
			select {
			case ready <- struct{}{}:
			default:
			}
		}
		if m.form.source == translationText {
			result, state := runTerminalText(ctx, m.translateText, m.form.text, opts.Config.Language, m.form.textModel)
			m.result = result
			update(state)
		} else {
			m.result = runTerminalTranslation(ctx, m.stop, opts, update)
		}
	}()
	return m.waitForTranslationUpdate()
}

func (m *terminalTranslationModel) markCaptionsReady() {
	if !m.options.MeasureTiming {
		return
	}
	if m.originalReady.IsZero() && strings.TrimSpace(m.state.Original) != "" {
		m.originalReady = time.Now()
	}
	if m.translationReady.IsZero() && strings.TrimSpace(m.state.Translation) != "" {
		m.translationReady = time.Now()
	}
}

func (m *terminalTranslationModel) stopCapture() {
	if !m.stopping {
		m.stopping = true
		close(m.stop)
		if m.form.source == translationText {
			m.cancelRun()
		}
		m.state.State = "stopping"
	}
}
func (m *terminalTranslationModel) hasResult() bool {
	return m.result.stage != nil && (m.result.AudioBytes > 0 || m.state.Original != "" || m.state.Translation != "")
}

// Reuse the speech workbench's inline painter, wrapping negotiation and cleanup.
// The native terminal session does not create an HTTP listener or browser page.
func runTerminalTranslationUI(parent context.Context, command *cli.Command, connect func(context.Context, audiolive.Config) (audiolive.Session, error), translateText terminalTextTranslator, input, output *os.File) (resultErr error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	width, height, err := term.GetSize(output.Fd())
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	terminal, err := cliterminal.NewOutput(ctx, executable, output)
	if err != nil {
		return audioFailure("Could not prepare terminal output.", err)
	}
	defer func() { resultErr = errors.Join(resultErr, terminal.Close()) }()
	m := newTerminalTranslationModel(ctx, cancel, command, connect, translateText)
	defer func() {
		if m.savedPath == "" && len(m.timingLines) == 0 {
			return
		}
		writeCtx, cancelWrite := context.WithTimeout(parent, time.Second)
		defer cancelWrite()
		if m.savedPath != "" {
			_, writeErr := terminal.WriteContext(writeCtx, []byte("Saved translation: "+readable.Text(m.savedPath)+"\n"))
			resultErr = errors.Join(resultErr, writeErr)
		}
		if len(m.timingLines) != 0 {
			_, writeErr := terminal.WriteContext(writeCtx, []byte(strings.Join(m.timingLines, "\n")+"\n"))
			resultErr = errors.Join(resultErr, writeErr)
		}
	}()
	inputState, err := term.GetState(input.Fd())
	if err != nil {
		return err
	}
	outputState, err := term.GetState(output.Fd())
	if err != nil {
		return err
	}
	defer func() {
		resultErr = errors.Join(resultErr, term.Restore(input.Fd(), inputState), term.Restore(output.Fd(), outputState))
	}()
	console := uv.NewConsole(input, output, os.Environ())
	if _, err = console.MakeRaw(); err != nil {
		return err
	}
	cursorOutput := &audioCursorOutput{output: terminal}
	painter := cliterminal.NewPainter(cursorOutput, cancel)
	defer painter.Stop()
	m.width, m.height = width, height
	m.dark = cliterminal.DarkBackground(os.Getenv("COLORFGBG"))
	profile := cliterminal.ColorProfile(output, os.Environ(), term.IsTerminal(output.Fd()))
	m.color = profile >= colorprofile.ANSI
	m.colorProfile = profile
	inline := &audioWorkbenchInline{model: m, painter: painter, output: output, profile: profile, cancel: cancel, cursorOutput: cursorOutput}
	program := tea.NewProgram(inline, tea.WithContext(ctx), tea.WithInput(input), tea.WithOutput(io.Discard), tea.WithoutSignalHandler(), tea.WithoutRenderer(), tea.WithWindowSize(width, height), tea.WithColorProfile(profile))
	listenerDone := make(chan struct{})
	go func() {
		defer close(listenerDone)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				w, h, sizeErr := term.GetSize(output.Fd())
				if sizeErr != nil {
					program.Send(audioWorkbenchSizeError{})
					return
				}
				if w != width || h != height {
					width, height = w, h
					program.Send(tea.WindowSizeMsg{Width: w, Height: h})
				}
			}
		}
	}()
	_, runErr := program.Run()
	contextErr := clioutput.DownloadContextError(ctx)
	cancel()
	exitCode, finalErr := m.finishPanel()
	<-listenerDone
	writeErr := painter.Stop()
	cleanupErr := cliterminal.CloseFrame(terminal, inline.close(), exitCode != 0 || contextErr != nil)
	resultErr = errors.Join(finalErr, runErr, contextErr, audioFailureIf("Could not finish the translation terminal session.", errors.Join(writeErr, inline.err, cleanupErr)))
	if exitCode != 0 {
		resultErr = errors.Join(cli.Exit("", exitCode), resultErr)
	}
	return resultErr
}

func (m *terminalTranslationModel) finishPanel() (int, error) {
	m.workers.Wait()
	m.collectCompletedSave()
	if lines := m.result.Timing.lines(); len(lines) != 0 {
		m.timingLines = lines
	}
	return m.exitCode, errors.Join(m.lastErr, m.result.Close(), m.closeTranslationHistory())
}
