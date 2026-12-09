package commandsuggest

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/stretchr/testify/require"
)

func TestCommandPickerSearchSelectAndCancel(t *testing.T) {
	candidates := []Candidate{{Command: "openai models list", Description: "List models"}, {Command: "openai help setup", Description: "Configure credentials"}}
	m := newCommandPicker(candidates, "Recent commands", FillPrompt)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.PasteMsg{Content: "credentials"})
	require.Equal(t, []int{1}, m.matches)
	require.Empty(t, m.result)
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.NotNil(t, cmd)
	require.Equal(t, "openai help setup", m.result.Command)
	require.True(t, m.done)
	for _, msg := range []tea.Msg{tea.KeyPressMsg{Code: tea.KeyEnter}, tea.PasteMsg{Content: "bad"}, tea.KeyPressMsg{Code: tea.KeyDown}} {
		m.Update(msg)
		require.Equal(t, "openai help setup", m.result.Command)
	}
	require.Equal(t, "\n\n", m.View().Content, "retain cursor rows until renderer shutdown completes")
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyEscape}, {Code: 'c', Mod: tea.ModCtrl}} {
		m := newCommandPicker(candidates, "Recent commands", FillPrompt)
		_, cmd := m.Update(key)
		require.NotNil(t, cmd)
		require.Empty(t, m.result)
		require.True(t, m.done)
	}
}

func TestCommandPickerGuidedInputUsesSelectedStandaloneRoute(t *testing.T) {
	candidates := []Candidate{{Command: "openai files --help"}, {Command: "openai files create", CanGuide: true}}
	f3 := tea.KeyPressMsg{Code: tea.KeyF3}
	for _, action := range []EnterAction{ShowHelp, StageCommand, FillPrompt} {
		m := newCommandPicker(candidates, "Explore commands", action)
		m.width, m.height = 80, 24
		require.NotContains(t, ansi.Strip(m.View().Content), "F3")
		m.Update(f3)
		require.False(t, m.done)
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		if action == ShowHelp {
			require.Contains(t, ansi.Strip(m.View().Content), "F3 guided input")
			m.Update(tea.KeyPressMsg{Code: tea.KeyF3, IsRepeat: true})
			require.False(t, m.done)
			m.Update(f3)
			require.True(t, m.guide)
		} else {
			require.NotContains(t, ansi.Strip(m.View().Content), "F3")
			m.Update(f3)
			require.False(t, m.done)
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			require.False(t, m.guide)
		}
		require.True(t, m.done)
		require.Equal(t, candidates[1], m.result)
	}
}

func TestCommandPickerGuideRequiresVisibleSelection(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai files create", CanGuide: true}}, "Explore commands", ShowHelp)
	m.width, m.height = 80, 24
	m.setupPrompt = "Update a synthetic profile"
	f3 := tea.KeyPressMsg{Code: tea.KeyF3}
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	m.Update(f3)
	require.True(t, m.confirmSetup)
	require.False(t, m.done)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(tea.PasteMsg{Content: "missing"})
	m.Update(f3)
	require.False(t, m.done)
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.readWindowSize = func() (int, int, error) { return 0, 0, io.ErrClosedPipe }
	m.Update(f3)
	require.False(t, m.done)
	m.readWindowSize = func() (int, int, error) { return 30, 8, nil }
	_, resize := m.Update(f3)
	require.NotNil(t, resize)
	m.Update(resize())
	m.Update(f3)
	require.False(t, m.done)
	m.readWindowSize = nil
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(f3)
	require.True(t, m.done)
	require.False(t, m.guide, "Enter must still show help")
}

func TestCommandPickerFullScreenPreservesSearchAndSelection(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list"}, {Command: "openai models retrieve"}}, "Explore commands", FillPrompt)
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m.Update(tea.PasteMsg{Content: "models"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	for _, key := range []tea.KeyPressMsg{{Code: 'g', Mod: tea.ModCtrl}, {Code: 'g', Mod: tea.ModCtrl, Text: "g"}} {
		m.Update(key)
		require.True(t, m.fullScreen)
		require.True(t, m.View().AltScreen)
		require.Contains(t, ansi.Strip(m.View().Content), "Ctrl+G compact")
		require.Equal(t, "models", string(m.query))
		require.Equal(t, 5, m.cursor)
		require.Equal(t, 1, m.selected)
		m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl, Text: "g", IsRepeat: true})
		require.True(t, m.fullScreen, "holding the shortcut must not oscillate")
		m.Update(key)
		require.False(t, m.View().AltScreen)
		require.Equal(t, 1, m.selected)
	}
	m.Update(tea.KeyPressMsg{Code: 'z', Text: "z"})
	require.Equal(t, "modelzs", string(m.query), "ordinary letters remain search input")
}

func TestCommandPickerFullScreenLayoutAndResize(t *testing.T) {
	candidates := make([]Candidate, 60)
	for i := range candidates {
		candidates[i] = Candidate{Command: fmt.Sprintf("openai future%02d", i), Description: "Inspect this command"}
	}
	for _, setup := range []string{"", "Update /tmp/synthetic/.zshrc"} {
		for _, size := range [][2]int{{40, 12}, {59, 13}, {60, 16}, {80, 24}, {160, 48}} {
			for _, query := range []string{"", "missing"} {
				t.Run(fmt.Sprintf("%dx%d/setup=%t/%s", size[0], size[1], setup != "", query), func(t *testing.T) {
					m := newCommandPicker(candidates, "Explore commands", ShowHelp)
					m.setupPrompt, m.fullScreen = setup, true
					m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
					m.Update(tea.PasteMsg{Content: query})
					if query == "" {
						for range 40 {
							m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
						}
					}
					view := m.View()
					plain := ansi.Strip(view.Content)
					lines := strings.Split(plain, "\n")
					require.True(t, view.AltScreen)
					require.Len(t, lines, size[1], "expanded layout fills available rows")
					for _, line := range lines {
						require.LessOrEqual(t, ansi.StringWidth(line), size[0]-1)
					}
					require.Contains(t, strings.Join(lines[len(lines)-3:], "\n"), "Ctrl+G compact")
					require.Contains(t, plain, "Esc cancels")
					if query == "" {
						require.Contains(t, plain, "› openai future40")
					} else {
						require.Contains(t, plain, "No matching commands")
					}
					m.Update(tea.WindowSizeMsg{Width: 20, Height: 6})
					require.True(t, m.View().AltScreen, "small terminals retain screen ownership")
					m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
					require.Equal(t, plain, ansi.Strip(m.View().Content), "resize preserves view state")
					m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
					require.False(t, m.View().AltScreen, "close through the inline cleanup frame")
				})
			}
		}
	}
}

func TestCommandPickerObservesOutputResize(t *testing.T) {
	candidates := []Candidate{
		{Command: "openai models list", Description: "List models"},
		{Command: "openai models retrieve", Description: "Retrieve a model"},
	}
	m := newCommandPicker(candidates, "Explore commands", ShowHelp)
	m.fullScreen = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})
	m.Update(tea.PasteMsg{Content: "models"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Equal(t, 1, m.selected)
	selected := candidates[m.matches[m.selected]]
	width, height := 30, 8
	m.readWindowSize = func() (int, int, error) { return width, height, nil }

	// A resize can arrive before the next poll. Enter must not accept the old frame.
	enter := tea.KeyPressMsg{Code: tea.KeyEnter}
	_, cmd := m.Update(enter)
	require.False(t, m.done)
	require.NotNil(t, cmd)
	size := cmd()
	require.Equal(t, tea.WindowSizeMsg{Width: 30, Height: 8}, size)
	m.Update(size)
	require.Contains(t, m.View().Content, "Resize to at least")
	m.Update(enter)
	require.False(t, m.done)

	// No keyboard input is needed to redraw when the window grows again.
	width, height = 100, 28
	firstPoll := m.Init()
	require.NotNil(t, firstPoll)
	_, cmd = m.Update(firstPoll())
	require.NotNil(t, cmd)
	batch, ok := cmd().(tea.BatchMsg)
	require.True(t, ok)
	require.Len(t, batch, 2)
	size = batch[0]()
	require.Equal(t, tea.WindowSizeMsg{Width: 100, Height: 28}, size)
	m.Update(size)
	require.Contains(t, m.View().Content, selected.Command)
	require.Equal(t, 1, m.selected)
	require.Equal(t, "models", string(m.query))
	m.Update(enter)
	require.Equal(t, selected, m.result)
	require.True(t, m.done)
}

func TestCommandPickerUnreadableOutputSizeBlocksEnter(t *testing.T) {
	for _, setup := range []bool{false, true} {
		for _, size := range []struct {
			name          string
			width, height int
			err           error
		}{
			{"read error", 120, 32, io.ErrClosedPipe},
			{"zero height", 120, 0, nil},
		} {
			t.Run(fmt.Sprintf("%s/setup=%t", size.name, setup), func(t *testing.T) {
				m := newCommandPicker([]Candidate{{Command: "openai models list"}}, "Explore commands", ShowHelp)
				m.width, m.height = 120, 32
				m.setupPrompt, m.confirmSetup = "Update a synthetic profile", setup
				m.readWindowSize = func() (int, int, error) { return size.width, size.height, size.err }
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				require.False(t, m.done)
				require.False(t, m.enableInsertion)
				require.Empty(t, m.result)

				m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
				require.False(t, m.confirmSetup)
				if setup { // The first Escape returns from setup to the picker.
					m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
				}
				require.True(t, m.done)
				require.Empty(t, m.result)
			})
		}
	}
}

func TestCommandPickerFullScreenSetupKeepsState(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list"}}, "Explore commands", ShowHelp)
	m.setupPrompt, m.fullScreen = "Update /tmp/synthetic/.zshrc", true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(tea.PasteMsg{Content: "models"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	require.True(t, m.confirmSetup)
	require.True(t, m.View().AltScreen)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.False(t, m.confirmSetup)
	require.True(t, m.View().AltScreen)
	require.Equal(t, "models", string(m.query))
	require.False(t, m.enableInsertion)
}

func TestCommandPickerHighlightsSearchWithoutChangingSelectedCommand(t *testing.T) {
	for _, tc := range []struct {
		name, command, description, query, commandMatch, descriptionMatch string
	}{
		{"case", "openai models list", "List available models", "MoDeLs", "models", "models"},
		{"multiple words", "openai models list", "List available models", "models list", "list", "List"},
		{"changing UTF-8 length", "openai future --name 'İK'", "Unicode", "ik", "İK", ""},
		{"combining mark", "openai future --name 'e\u0301'", "Unicode", "e", "e\u0301", ""},
		{"emoji modifier", "openai future --name '👍🏽'", "Emoji", "👍", "👍🏽", ""},
		{"overlap", "openai future --name banana", "Overlap", "ban bana", "bana", ""},
		{"description only", "openai help setup", "Configure credentials", "credentials", "", "credentials"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, color := range []bool{false, true} {
				m := newCommandPicker([]Candidate{{Command: tc.command, Description: tc.description}, {Command: tc.command + " --format json", Description: tc.description}}, "Commands", FillPrompt)
				m.color, m.backgroundKnown = color, true
				m.Update(tea.WindowSizeMsg{Width: 94, Height: 15})
				m.Update(tea.PasteMsg{Content: tc.query})
				view := m.View().Content
				require.Contains(t, ansi.Strip(view), tc.command)
				require.NotContains(t, view, "\x1b[4m")
				if tc.commandMatch != "" {
					require.Contains(t, view, "\x1b[1m"+tc.commandMatch+"\x1b[22m")
				}
				if tc.descriptionMatch != "" {
					require.Contains(t, view, "\x1b[1m"+tc.descriptionMatch+"\x1b[22m")
				}
				for _, line := range strings.Split(view, "\n") {
					if strings.HasPrefix(ansi.Strip(line), "  › ") {
						// The selected command remains one uninterrupted styled span.
						commandSpan := line[strings.Index(line, tc.command):]
						require.NotContains(t, strings.TrimSuffix(commandSpan, ansi.ResetStyle), ansi.ResetStyle)
					}
				}
				require.Empty(t, m.result)
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
				require.Equal(t, tc.command, m.result.Command)
			}
		})
	}
}

func TestCommandPickerClippedMatchesEndBeforeFooter(t *testing.T) {
	word := strings.Repeat("界", 80)
	for _, candidate := range []Candidate{
		{Command: "openai future --name '" + word + "'"},
		{Command: "openai future", Description: word},
	} {
		m := newCommandPicker([]Candidate{candidate}, "Commands", FillPrompt)
		m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
		m.Update(tea.PasteMsg{Content: word})
		view := m.View().Content
		detailEnd := strings.Index(view, "\n  \n  ↑↓")
		require.Positive(t, detailEnd)
		require.Contains(t, view[:detailEnd], "\x1b[1m界")
		require.True(t, strings.HasSuffix(view[:detailEnd], "\x1b[22m"))
		for _, line := range strings.Split(view, "\n") {
			require.LessOrEqual(t, ansi.StringWidth(line), 39)
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		require.Equal(t, candidate.Command, m.result.Command)
	}
}

func TestCommandPickerFramePreservesWrappedHighlights(t *testing.T) {
	word := strings.Repeat("界", 80)
	for _, color := range []bool{false, true} {
		m := newCommandPicker([]Candidate{{Command: "openai future", Description: word}}, "Commands", FillPrompt)
		m.color, m.backgroundKnown = color, true
		m.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
		m.Update(tea.PasteMsg{Content: word})
		rows := 0
		for _, line := range strings.Split(m.View().Content, "\n") {
			if !strings.HasPrefix(ansi.Strip(line), "  │   界") {
				continue
			}
			rows++
			on, off := strings.Index(line, "\x1b[1m"), strings.LastIndex(line, "\x1b[22m")
			require.GreaterOrEqual(t, on, 0)
			require.Less(t, on, strings.Index(line, "界"))
			require.Greater(t, off, strings.LastIndex(line, "界"))
			require.Less(t, off, strings.LastIndex(line, "│"))
		}
		require.Equal(t, 2, rows)
	}
}

func TestCommandPickerNoMatchesAndSmallWindowCannotSelect(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list"}}, "Explore commands", ShowHelp)
	m.Update(tea.WindowSizeMsg{Width: 39, Height: 11})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.done)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.PasteMsg{Content: "not-found"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.done)
	require.Contains(t, m.View().Content, "No matching commands")
}

func TestCommandPickerSectionDividers(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		color, known, dark    bool
		fill, edge, secondary string
	}{
		{"light", true, true, false, "#E9EFFE", "#BAC4D8", "#657087"},
		{"dark", true, true, true, "#343D58", "#51566B", "#A4ACC2"},
		{"unknown background", true, false, true, "", "", ""},
		{"monochrome", false, true, true, "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newCommandPicker([]Candidate{{Command: "openai models list"}}, "Explore commands", ShowHelp)
			m.width, m.height = 80, 24
			m.color, m.backgroundKnown, m.dark = tc.color, tc.known, tc.dark
			const ruleWidth = 72 // 80 columns minus the framed picker's margins and padding.
			want := terminal.SectionDivider(ruleWidth, tc.color && tc.known, tc.fill, tc.edge, tc.secondary)
			rules := 0
			for _, line := range strings.Split(m.View().Content, "\n") {
				if strings.Trim(ansi.Strip(line), " │") == strings.Repeat("─", ruleWidth) {
					require.Contains(t, line, want)
					if !tc.color || !tc.known {
						require.Equal(t, ansi.Strip(line), line)
					}
					rules++
				}
			}
			require.Equal(t, 2, rules)
		})
	}
}

func TestCommandPickerEditingNavigationAndRenderBounds(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list", Description: "List models"}, {Command: "openai help setup", Description: "Setup"}, {Command: "openai files list", Description: "Files"}}, "Explore commands", FillPrompt)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	require.Equal(t, 1, m.selected)
	m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	require.Zero(t, m.selected)
	m.Update(tea.PasteMsg{Content: "models list"})
	require.Equal(t, []int{0}, m.matches)
	before := string(m.query)
	m.Update(tea.PasteMsg{Content: "bad\n\r\x1b"})
	require.Equal(t, before, string(m.query))
	lines := strings.Split(m.View().Content, "\n")
	require.LessOrEqual(t, len(lines), 11)
	for _, line := range lines {
		require.LessOrEqual(t, ansi.StringWidth(line), 40)
	}
	require.Contains(t, m.View().Content, "Enter fills prompt")
	require.Contains(t, m.View().Content, "Esc cancels")
}

func TestPickerSetupRequiresVisibleConfirmationAndKeepsSelection(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai transcribe"}}, "Explore commands", ShowHelp)
	m.setupPrompt = "Add the shell hook to:\n~/.zshrc"
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	require.Contains(t, ansi.Strip(m.View().Content), "› openai transcribe")
	require.Contains(t, ansi.Strip(m.View().Content), "F2 shell setup")
	m.Update(tea.PasteMsg{Content: "transcribe"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	require.Contains(t, m.View().Content, "~/.zshrc")
	require.False(t, m.done)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.False(t, m.confirmSetup)
	require.Equal(t, "transcribe", string(m.query))
	m.Update(tea.KeyPressMsg{Code: tea.KeyF2})
	m.Update(tea.WindowSizeMsg{Width: 25, Height: 10})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.done)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.True(t, m.done)
	require.True(t, m.enableInsertion)
	require.Empty(t, m.result)
}

func TestPickerRejectsNonTerminalAndCanceledContext(t *testing.T) {
	_, err := Pick(context.Background(), nil, nil, []Candidate{{Command: "openai models list"}}, "Commands", FillPrompt, "", false)
	require.Error(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Pick(ctx, nil, nil, nil, "Commands", FillPrompt, "", true)
	require.ErrorIs(t, err, context.Canceled)
}

type shortPickerWriter struct{ calls int }

func (w *shortPickerWriter) Write(data []byte) (int, error) { w.calls++; return len(data) - 1, nil }

func TestCommandPickerOutputFailureCancelsAndPreservesError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	writer := &shortPickerWriter{}
	output := &pickerOutput{writer: writer, cancel: cancel}
	_, err := io.WriteString(output, "frame")
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.ErrorIs(t, output.failure(), io.ErrShortWrite)
	_, err = output.Write([]byte("again"))
	require.ErrorIs(t, err, io.ErrShortWrite)
	require.Equal(t, 1, writer.calls)
}

func TestCommandPickerQueryEditingAndWideCursor(t *testing.T) {
	m := newCommandPicker(nil, "Commands", FillPrompt)
	m.Update(tea.PasteMsg{Content: "models list"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDelete})
	require.Equal(t, "odels list", string(m.query))
	m.Update(tea.KeyPressMsg{Code: 'm', Text: "m"})
	require.Equal(t, "models list", string(m.query))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	require.Equal(t, "models lis", string(m.query))
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	require.Empty(t, m.query)
	m.Update(tea.PasteMsg{Content: strings.Repeat("界", 300)})
	require.Len(t, m.query, 256)
	view, cursor := m.queryView(36)
	require.LessOrEqual(t, ansi.StringWidth(view), 36)
	require.Less(t, cursor, 36)
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	m.Update(tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl})
	require.Empty(t, m.query)
}

func TestCommandPickerRejectedPastePreservesSelection(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list"}, {Command: "openai files list"}}, "Commands", FillPrompt)
	m.Update(tea.PasteMsg{Content: "list"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	before := string(m.query)
	cursor := m.cursor
	matches := append([]int(nil), m.matches...)
	selected := m.selected
	m.Update(tea.PasteMsg{Content: "bad\n"})
	require.Equal(t, before, string(m.query))
	require.Equal(t, cursor, m.cursor)
	require.Equal(t, matches, m.matches)
	require.Equal(t, selected, m.selected)
}

// Exercise the smallest supported frame and wider terminal cells. These
// assertions protect usable controls, scrolling, and cursor ownership, not styles.
func TestCommandPickerResponsiveRenderBounds(t *testing.T) {
	wideQuery := strings.Repeat("界", 120)
	wideCommand := "openai future --name '" + strings.Repeat("界🦊", 70) + "'"
	scenarios := []struct {
		name, query string
		candidates  []Candidate
		empty       bool
	}{
		{"short", "", []Candidate{{Command: "openai models list", Description: "List available models"}, {Command: "openai files list", Description: "List files"}}, false},
		{"guided", "", []Candidate{{Command: "openai files create", CanGuide: true}, {Command: "openai models list", CanGuide: true}}, false},
		{"wide", wideQuery, []Candidate{{Command: wideCommand, Description: wideQuery + " " + strings.Repeat("Unicode description 🦊 e\u0301 ", 50)}, {Command: wideCommand + " --format json", Description: wideQuery}}, false},
		{"empty", "no-such-command", []Candidate{{Command: "openai models list", Description: "List models"}}, true},
	}
	for _, width := range []int{40, 59, 60, 80, 120} {
		for _, height := range []int{12, 13, 15, 16, 24} {
			for _, action := range []EnterAction{ShowHelp, FillPrompt, StageCommand} {
				for _, scenario := range scenarios {
					t.Run(fmt.Sprintf("%dx%d/action=%s/%s", width, height, action, scenario.name), func(t *testing.T) {
						m := newCommandPicker(scenario.candidates, "Explore commands", action)
						if scenario.name == "guided" {
							m.setupPrompt = "Update a synthetic profile"
						}
						m.Update(tea.WindowSizeMsg{Width: width, Height: height})
						if scenario.query != "" {
							m.Update(tea.PasteMsg{Content: scenario.query})
						}
						// Move beyond the first result. Tiny frames must keep selection visible.
						if !scenario.empty {
							m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
						}
						view := m.View()
						plain := ansi.Strip(view.Content)
						lines := strings.Split(plain, "\n")
						require.LessOrEqual(t, len(lines), height-1)
						for _, line := range lines {
							require.LessOrEqual(t, ansi.StringWidth(line), width-1)
						}
						require.NotNil(t, view.Cursor)
						queryRow := 1
						if height > 12 {
							queryRow = 2
						}
						queryPrefix, queryStart, querySuffix := "  Search  ", 10, ""
						if width >= 60 && height >= 16 {
							queryPrefix, queryStart, querySuffix = "  │ Search  ", 12, " │"
						}
						require.Equal(t, queryRow, view.Cursor.Y)
						require.Equal(t, tea.CursorBar, view.Cursor.Shape)
						require.True(t, view.Cursor.Blink)
						require.GreaterOrEqual(t, view.Cursor.X, 10)
						require.Less(t, view.Cursor.X, width-1)
						require.True(t, strings.HasPrefix(lines[view.Cursor.Y], queryPrefix))
						if scenario.query == "" {
							require.Equal(t, queryStart, view.Cursor.X)
						} else {
							// At query end, the cursor follows its visible text, including wide cells.
							queryLine := strings.TrimRight(strings.TrimSuffix(lines[view.Cursor.Y], querySuffix), " ")
							require.Equal(t, ansi.StringWidth(queryLine), view.Cursor.X)
						}
						require.Contains(t, plain, "Esc cancels")
						if scenario.name == "guided" {
							require.Contains(t, plain, "F2 shell setup")
							require.Equal(t, action == ShowHelp, strings.Contains(plain, "F3 guided input"))
						}
						if scenario.empty {
							require.Contains(t, plain, "No matching commands")
							require.NotContains(t, plain, "Enter fills prompt")
							require.NotContains(t, plain, "Enter "+string(action))
							require.NotContains(t, plain, "› ")
						} else {
							require.Contains(t, plain, "› ")
							require.Contains(t, plain, "↑↓ choose")
							require.Contains(t, plain, "Enter "+string(action))
						}
					})
				}
			}
		}
	}
}

func TestCommandPickerQueryCursorTracksVisibleWideCells(t *testing.T) {
	m := newCommandPicker([]Candidate{{Command: "openai models list"}}, "Commands", FillPrompt)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.Update(tea.PasteMsg{Content: "界e\u0301🦊"})
	view := m.View()
	require.Equal(t, 10+ansi.StringWidth("界e\u0301🦊"), view.Cursor.X)
	require.Equal(t, 1, view.Cursor.Y)
	m.Update(tea.KeyPressMsg{Code: tea.KeyHome})
	require.Equal(t, 10, m.View().Cursor.X)
	m.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, 12, m.View().Cursor.X)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	require.Equal(t, 12+ansi.StringWidth("界e\u0301🦊"), m.View().Cursor.X)
	require.Equal(t, 2, m.View().Cursor.Y)
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	require.Equal(t, 1, m.View().Cursor.Y)
}
