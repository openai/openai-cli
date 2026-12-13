package decisions

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func testEditor(t *testing.T) *editor {
	t.Helper()
	pages := []requestPage{{d: testDraft(t, ticket)}}
	frames := &atomic.Uint64{}
	return &editor{ctx: t.Context(), pages: pages, requestPage: &pages[0], width: 88, height: 25, frames: frames, inputFrame: frames}
}

func letter(s rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: s, Text: string(s)} }
func ctrl(s rune) tea.KeyPressMsg   { return tea.KeyPressMsg{Code: s, Mod: tea.ModCtrl} }

func TestEditorTypingAfterTab(t *testing.T) {
	m := testEditor(t)
	m.d.questions = []question{newQuestion()}
	m.focus = 6 // First choice
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.PasteMsg{Content: "Sales"})
	m.key(tea.KeyPressMsg{Code: tea.KeyTab})
	for _, r := range "Billing enquiry" {
		require.Nil(t, m.key(letter(r)))
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	require.True(t, m.editing)
	require.Equal(t, "Sales", string(m.value.Text))
	require.Len(t, m.d.questions, 1)
	require.Equal(t, "Billing enquiry", m.d.questions[0].options[1].label)
	m.Update(tea.WindowSizeMsg{Width: 22, Height: 5})
	require.Nil(t, m.key(letter('q')))
	m.Update(tea.WindowSizeMsg{Width: 88, Height: 25})
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.False(t, m.editing)
	require.Equal(t, "Sales", m.d.questions[0].options[0].label)
	m.key(tea.KeyPressMsg{Code: tea.KeyDown, Mod: tea.ModCtrl})
	require.Equal(t, "Sales", m.d.questions[0].options[1].label)
	m.key(ctrl('d'))
	require.Len(t, m.d.questions[0].options, 2)
}

func TestEditorQuestionsAndLevels(t *testing.T) {
	m := testEditor(t)
	m.key(letter('n'))
	require.Len(t, m.d.questions, 4)
	m.key(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, "predicate", m.d.questions[3].kind)
	m.key(tea.KeyPressMsg{Code: tea.KeyRight})
	q := &m.d.questions[3]
	require.Equal(t, "score", q.kind)
	q.options = make([]option, 10)
	for i, f := range m.fields() {
		if f.action == "add" {
			m.focus = i
		}
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.editing)
	require.Contains(t, m.notice, "10 levels")
	m.key(letter('['))
	require.Equal(t, 2, m.question)
	m.key(letter(']'))
	m.key(letter('x'))
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Len(t, m.d.questions, 4)
	m.key(letter('x'))
	m.key(letter('y'))
	require.Len(t, m.d.questions, 3)
	require.Equal(t, 2, m.question)
}

func TestEditorReviewBeforeOneSubmission(t *testing.T) {
	m := testEditor(t)
	var calls atomic.Int32
	m.send = func(ctx context.Context, b []byte) ([]byte, error) {
		calls.Add(1)
		return []byte(`{"answers":[{"type":"refusal","name":null,"probabilities":[{}]},{"type":"predicate","probability":0.29},{"type":"score","score":0.99,"confidence":0.98}]}`), nil
	}
	m.key(ctrl('r'))
	require.Equal(t, "review", m.mode)
	require.Nil(t, m.key(letter('y')), "queued key before review output")
	m.View()
	m.frames.Add(1)
	require.Nil(t, m.key(tea.KeyPressMsg{Code: tea.KeyEnter}))
	m.key(letter('c'))
	require.Equal(t, "command", m.mode)
	m.key(letter('b'))
	require.Nil(t, m.key(letter('y')), "must see review again")
	require.Zero(t, calls.Load())
	m.View()
	m.frames.Add(1)
	wait := m.key(letter('y'))
	require.NotNil(t, wait)
	require.Equal(t, "sending", m.mode)
	require.Nil(t, m.key(letter('y')))
	m.Update(wait())
	m.workers.Wait()
	require.Equal(t, int32(1), calls.Load())
	require.Equal(t, "answers", m.mode)
	view := ansi.Strip(m.View().Content)
	for _, s := range []string{"Model declined", "29% probability true", "Score 0.99", "98% confidence"} {
		require.Contains(t, view, s)
	}
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "output", m.mode)
	require.Contains(t, m.View().Content, "probability")
	m.key(letter('i'))
	require.Equal(t, "input", m.mode)
	m.key(letter('b'))
	require.Equal(t, "answers", m.mode)
	m.key(letter('e'))
	require.Empty(t, m.mode)
}

func TestEditorCoalescedConfirmation(t *testing.T) {
	m := testEditor(t)
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer r.Close()
	defer w.Close()
	reader := &editorInput{File: r, written: m.frames}
	m.inputFrame = &reader.seen
	_, err = w.Write([]byte("\t\x12y"))
	require.NoError(t, err)
	buf := make([]byte, 3)
	n, err := reader.Read(buf)
	require.NoError(t, err)
	require.Equal(t, 3, n)
	m.key(tea.KeyPressMsg{Code: tea.KeyTab})
	m.key(ctrl('r'))
	m.frames.Add(1) // A pending edit repaint finishes during review layout.
	m.View()
	m.frames.Add(1) // Review finally reaches the terminal.
	require.Nil(t, m.key(letter('y')))
	require.Equal(t, "review", m.mode)
	require.Contains(t, m.notice, "press y")
	_, err = w.Write([]byte("y"))
	require.NoError(t, err)
	_, err = reader.Read(buf)
	require.NoError(t, err)
	m.send = func(context.Context, []byte) ([]byte, error) { return nil, errors.New("sent") }
	wait := m.key(letter('y'))
	require.NotNil(t, wait)
	require.ErrorContains(t, wait().(reply).err, "sent")
	m.workers.Wait()
}

func TestEditorCancellationAndErrors(t *testing.T) {
	m := testEditor(t)
	ctx, cancel := context.WithCancel(t.Context())
	m.ctx = ctx
	started := make(chan struct{})
	m.send = func(ctx context.Context, _ []byte) ([]byte, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	m.review()
	m.View()
	m.frames.Add(1)
	wait := m.key(letter('y'))
	<-started
	m.Update(tea.WindowSizeMsg{Width: 20, Height: 5})
	require.Nil(t, m.key(letter('q')))
	require.NotNil(t, m.key(ctrl('c')))
	require.Equal(t, 130, m.failure.(cli.ExitCoder).ExitCode())
	cancel()
	m.workers.Wait()
	require.ErrorIs(t, wait().(reply).err, context.Canceled)
	failure := errors.New("server failure")
	r := submitDraft(t.Context(), m.d, func(context.Context, []byte) ([]byte, error) { return nil, failure })
	require.ErrorIs(t, r.err, failure)
}

func TestEditorSwitchRequests(t *testing.T) {
	m := testEditor(t)
	m.d.input.photos = []attachment{{url: "data:image/png;base64,cHJpdmF0ZQ=="}}
	m.key(letter('i'))
	require.Equal(t, "input", m.mode)
	require.NotContains(t, m.View().Content, "cHJpdmF0ZQ==")
	require.Contains(t, m.View().Content, "base64,...")
	m.key(letter('b'))
	m.mode = "answers"
	m.answers = []answer{{Kind: "refusal"}}
	m.response = []byte(`{"answers":[{"type":"refusal"}]}`)
	m.key(ctrl('n'))
	require.Equal(t, 1, m.page)
	require.Empty(t, m.answers)
	require.Empty(t, m.d.input.text)
	m.d.input.text = "second input"
	m.key(letter('1'))
	require.Equal(t, "answers", m.mode)
	require.Equal(t, "@receipt", m.d.input.text)
	m.key(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "output", m.mode)
	m.key(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Empty(t, m.mode)
	require.Equal(t, "second input", m.d.input.text)
	require.Empty(t, m.response)
	m.key(letter('i'))
	m.key(tea.KeyPressMsg{Code: tea.KeyLeft})
	require.Equal(t, "input", m.mode)
	m.key(letter('b'))
	require.Equal(t, "answers", m.mode)
	m.key(letter('2'))
	m.focus = m.typeRow()
	m.key(tea.KeyPressMsg{Code: tea.KeyRight})
	require.Equal(t, 1, m.page)
	require.Equal(t, "predicate", m.d.questions[0].kind)
}

func TestEditorTerminalSizeAndControls(t *testing.T) {
	m := testEditor(t)
	m.d.input.text = "line\x1b]52;c;hidden\a\n" + strings.Repeat("文", 90)
	m.d.model = strings.Repeat("model-", 30)
	m.d.input.photos = []attachment{{url: "data:image/png;base64,AAAA", path: "evil\x1b[31m.png"}}
	m.d.questions[0].instructions.text = strings.Repeat("a", 110) + " tail"
	m.color = true
	for _, width := range []int{40, 50, 78, 79, 100, 180} {
		for _, height := range []int{12, 17, 33} {
			m.width, m.height = width, height
			for _, mode := range []string{"", "review", "sending", "picture", "command"} {
				m.mode = mode
				s := m.View().Content
				require.NotContains(t, s, "\x1b]52;")
				require.NotContains(t, s, "\x1b[31m")
				lines := strings.Split(s, "\n")
				require.Less(t, len(lines), height)
				for _, line := range lines {
					require.Less(t, ansi.StringWidth(line), width, "%s %q", mode, line)
				}
			}
		}
	}
	m.color = false
	require.Equal(t, m.picture(&m.d.input.photos[0], 42, 12), m.picture(&m.d.input.photos[0], 42, 12))
	m.mode = "review"
	m.showPicture()
	require.Equal(t, "picture", m.mode)
	m.key(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, "review", m.mode)
}
