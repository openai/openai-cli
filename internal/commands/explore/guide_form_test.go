package explore

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

func testGuide(fields ...guideField) *guideForm {
	m := newGuide(fields, []string{"future", "create"}, nil, "openai", "bash")
	m.width, m.height = 80, 24
	return m
}

func guideCtrl(key rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl} }

func TestGuideBuildsArgumentsAndRequiresSeparateConfirmation(t *testing.T) {
	m := testGuide(guideField{name: "tag", required: true, repeatable: true},
		guideField{name: "enabled", boolean: true, choices: []string{"true", "false"}},
		guideField{name: "count"}, guideField{name: "optional"})
	m.Update(guideCtrl('s'))
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(guideCtrl('r'))
	require.False(t, m.done)
	require.Empty(t, m.preview)
	require.Equal(t, 0, m.active)
	require.Contains(t, m.notice, "--tag")
	m.Update(tea.PasteMsg{Content: "a team's tag"})
	m.Update(guideCtrl('n'))
	m.Update(tea.PasteMsg{Content: "-new"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(tea.PasteMsg{Content: "invalid"})
	m.Update(guideCtrl('r'))
	require.Contains(t, m.notice, "true or false")
	m.Update(guideCtrl('t'))
	m.Update(guideCtrl('t'))
	m.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	m.Update(tea.PasteMsg{Content: "0"})
	m.Update(guideCtrl('r'))
	require.Equal(t, []string{"future", "create", "--tag", "a team's tag", "--tag=-new", "--enabled=false", "--count", "0"}, m.argv)
	require.Contains(t, m.preview, "'a team'\\''s tag'")
	m.Update(guideCtrl('s'))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.False(t, m.done)
	old := guideReviewReady(m.revision)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.Update(guideCtrl('r'))
	m.Update(old)
	require.False(t, m.confirmable)
	m.Update(guideReviewReady(m.revision))
	m.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl, IsRepeat: true})
	require.False(t, m.done)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(guideCtrl('s'))
	require.Equal(t, guidePrint, m.action)
	require.True(t, m.done)
}

func TestGuideRejectsUnsafeInputAndKeepsDraft(t *testing.T) {
	m := testGuide(guideField{name: "value"})
	m.secrets = []string{"fixture-credential"}
	for _, raw := range []string{"\x1b[2J", "one\ntwo", "\u202eabc", "\xff", "fixture-credential"} {
		m.Update(tea.PasteMsg{Content: raw})
		require.Empty(t, m.fields[0].input.Text)
		require.NotEmpty(t, m.notice)
	}
	for _, key := range []rune{tea.KeyDelete, tea.KeyBackspace} {
		m.Update(tea.PasteMsg{Content: "fixture-!credential"})
		m.fields[0].input.Cursor = len("fixture-")
		if key == tea.KeyBackspace {
			m.fields[0].input.Cursor++
		}
		m.Update(tea.KeyPressMsg{Code: key})
		require.NotContains(t, m.View().Content, "fixture-credential")
		require.Empty(t, m.fields[0].input.Text)
	}
	m.Update(tea.PasteMsg{Content: "future-value"})
	m.Update(guideCtrl('r'))
	m.Update(tea.PasteMsg{Content: "extra"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Empty(t, m.argv)
	require.Equal(t, "future-value", string(m.fields[0].input.Text))
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.True(t, m.done)
	require.Equal(t, guideCancel, m.action)
}

func TestGuideLongReviewRequiresLastPageAtCurrentSize(t *testing.T) {
	m := testGuide(guideField{name: "value"})
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
	m.Update(tea.PasteMsg{Content: strings.Repeat("界", 140)})
	for _, line := range strings.Split(m.View().Content, "\n") {
		require.Less(t, ansi.StringWidth(line), 40)
	}
	m.Update(guideCtrl('r'))
	require.Positive(t, m.lastOffset())
	require.Equal(t, m.preview, strings.Join(m.previewLines(), ""))
	m.Update(guideCtrl('s'))
	require.False(t, m.done)
	for i := 0; i < m.lastOffset(); i++ {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	old := guideReviewReady(m.revision)
	m.Update(tea.WindowSizeMsg{Width: 38, Height: 12})
	m.Update(old)
	require.Contains(t, m.View().Content, "Resize")
	m.Update(guideCtrl('s'))
	require.False(t, m.done)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.Update(guideReviewReady(m.revision))
	m.readSize = func() (int, int, error) { return 86, 30, nil }
	m.Update(guideCtrl('s'))
	require.False(t, m.done)
	m.readSize = nil
	m.Update(guideCtrl('s'))
	require.True(t, m.done)
	require.Equal(t, guideRun, m.action)
}

func TestGuideAlternativeRequestInputs(t *testing.T) {
	m := testGuide(guideField{name: "input", required: true, fromRequest: true},
		guideField{name: "input-structured", structuredFor: "input"},
		guideField{name: "request-file", requestFile: true},
		guideField{name: "output", required: true})
	m.fields[1].input.Insert("[1,2]")
	m.fields[3].input.Insert("test.out")
	m.review()
	require.Equal(t, "openai future create --input-structured '[1,2]' --output test.out", m.preview)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	m.fields[0].input.Insert("conflict")
	m.review()
	require.Contains(t, m.notice, "either")
	require.Empty(t, m.preview)
	m.fields[0].input.Clear()
	m.fields[1].input.Clear()
	m.fields[2].input.Insert("request.json")
	m.fields[3].input.Clear()
	m.review()
	require.Contains(t, m.notice, "--output")
	m.fields[3].input.Insert("test.out")
	m.review()
	require.Equal(t, "openai future create --request-file request.json --output test.out", m.preview)
}
