package skills

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/require"
)

func testUsePicker(t *testing.T) *usePicker {
	t.Helper()
	m := &usePicker{
		ctx: t.Context(), width: 80, height: 24,
		catalog: []openai.Skill{
			{ID: "skill_first", Name: "Drafts", DefaultVersion: "1", LatestVersion: "2"},
			{ID: "skill_second", Name: "Meeting notes", DefaultVersion: "1", LatestVersion: "2"},
		},
		load: func(ctx context.Context, id string) ([]openai.SkillVersion, error) {
			return []openai.SkillVersion{{SkillID: id, Version: "2"}, {SkillID: id, Version: "1"}}, ctx.Err()
		},
	}
	m.filter()
	return m
}

func press(m *usePicker, code rune) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: code})
	return cmd
}

func settleReview(m *usePicker) {
	m.writes.Add(1)
	m.lastReviewInput = time.Time{}
}

func TestUsePickerRejectsBufferedConfirmation(t *testing.T) {
	for _, tc := range []string{"text", "repeated right", "paste", "unpainted yes", "resize", "after yes"} {
		t.Run(tc, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := testUsePicker(t)
				m.Update(press(m, tea.KeyEnter)())
				press(m, tea.KeyEnter)
				m.Update(tea.PasteMsg{Content: "Write notes"})
				press(m, tea.KeyTab)
				m.writes.Add(1)
				switch tc {
				case "text", "repeated right", "paste":
					var event tea.Msg = tea.KeyPressMsg{Code: 'x', Text: "x"}
					if tc == "repeated right" {
						event = tea.KeyPressMsg{Code: tea.KeyRight}
					} else if tc == "paste" {
						event = tea.PasteMsg{Content: "pasted"}
					}
					// Queued input can outlast the initial redraw by many frames.
					for range 200 {
						time.Sleep(time.Millisecond)
						m.Update(event)
						m.writes.Add(1)
					}
					press(m, tea.KeyRight)
					require.False(t, m.yes)
				default:
					press(m, tea.KeyLeft)
					time.Sleep(time.Second)
					press(m, tea.KeyRight)
					time.Sleep(time.Second)
					require.True(t, m.yes)
					if tc == "resize" {
						m.writes.Add(1)
						m.Update(tea.WindowSizeMsg{Width: 20, Height: 8})
						m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
					} else if tc == "after yes" {
						m.writes.Add(1)
						m.Update(tea.PasteMsg{Content: "more text"})
					}
				}
				press(m, tea.KeyEnter)
				require.True(t, m.done)
				require.False(t, m.confirmed)
			})
		})
	}
}

func TestUsePickerDefaultYes(t *testing.T) {
	for _, key := range []string{"send", "decline", "queued enter", "undrawn", "repeat"} {
		t.Run(key, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := testUsePicker(t)
				m.Update(press(m, tea.KeyEnter)())
				press(m, tea.KeyEnter)
				m.Update(tea.PasteMsg{Content: "Write notes"})
				// Legacy terminals can emit ordinary Enter keys at any repeat rate.
				for _, delay := range []time.Duration{0, 500, 210, 30} {
					time.Sleep(delay * time.Millisecond)
					press(m, tea.KeyEnter)
					m.writes.Add(1)
					require.Equal(t, enterTask, m.step)
					require.Contains(t, m.View().Content, "Press Tab")
				}
				press(m, tea.KeyTab)
				require.Contains(t, m.View().Content, "[Yes]")
				require.Contains(t, m.View().Content, "Enter send")
				if key != "undrawn" {
					m.writes.Add(1)
				}
				if key != "queued enter" {
					time.Sleep(500 * time.Millisecond)
				}
				if key == "decline" {
					press(m, tea.KeyLeft)
					require.Contains(t, m.View().Content, "Enter cancel")
				}
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, IsRepeat: key == "repeat"})
				require.Equal(t, key != "repeat", m.done)
				require.Equal(t, key == "send", m.confirmed)
			})
		})
	}
}

func TestUsePickerSelectionAndReview(t *testing.T) {
	m := testUsePicker(t)
	m.Update(tea.PasteMsg{Content: "missing"})
	require.Nil(t, press(m, tea.KeyEnter))
	require.Contains(t, m.View().Content, "No matching skills")
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: "MEETING"})
	require.Equal(t, []int{1}, m.matches)
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: "skill_SEC"})
	m.Update(press(m, tea.KeyEnter)())
	require.Equal(t, "skill_second", m.versions[m.version].SkillID)
	require.Equal(t, "1", m.versions[m.version].Version)
	require.Contains(t, m.View().Content, "› v1  default")
	require.Contains(t, m.View().Content, "v2  latest")
	press(m, tea.KeyUp)
	press(m, tea.KeyEnter)
	press(m, tea.KeyTab)
	require.Equal(t, enterTask, m.step)
	const task = "@notes\nUse meeting notes.  "
	m.Update(tea.PasteMsg{Content: task})
	press(m, tea.KeyTab)
	for _, want := range []string{"skill_second", "v2", "Meeting notes", "[Yes]", "Model and Hosted Shell charges may apply."} {
		require.Contains(t, m.View().Content, want)
	}
	m.Update(tea.PasteMsg{Content: "y\n"})
	require.False(t, m.yes)
	press(m, tea.KeyRight)
	require.False(t, m.yes, "queued navigation before the review is drawn")
	settleReview(m)
	press(m, tea.KeyRight)
	require.True(t, m.yes)
	press(m, tea.KeyEscape)
	require.Equal(t, enterTask, m.step)
	require.Equal(t, task, string(m.task.Text))
	press(m, tea.KeyTab)
	require.True(t, m.yes)
	press(m, 'y')
	require.False(t, m.yes, "buffered task text must not authorize a request")
	settleReview(m)
	press(m, tea.KeyRight)
	require.False(t, m.confirmed)
	settleReview(m) // Yes is visible. A second Right does not redraw it.
	press(m, tea.KeyRight)
	settleReview(m)
	press(m, tea.KeyEnter)
	require.True(t, m.confirmed)
	require.Equal(t, "2", m.versions[m.version].Version)
}

func TestUsePickerBackAndCancel(t *testing.T) {
	m := testUsePicker(t)
	old := press(m, tea.KeyEnter)
	request := m.pending
	press(m, tea.KeyEscape)
	require.ErrorIs(t, request.Err(), context.Canceled)
	press(m, tea.KeyDown)
	current := press(m, tea.KeyEnter)
	m.Update(old())
	require.Equal(t, loadVersions, m.step)
	m.Update(current())
	require.Equal(t, "skill_second", m.versions[m.version].SkillID)
	press(m, tea.KeyEnter)
	m.Update(tea.PasteMsg{Content: "Summarize"})
	press(m, tea.KeyTab)
	press(m, tea.KeyEnter)
	require.True(t, m.done)
	require.False(t, m.confirmed)

	m = testUsePicker(t)
	m.Update(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	require.True(t, m.done)
	require.False(t, m.confirmed)
}

func TestUsePickerLoadFailure(t *testing.T) {
	m := testUsePicker(t)
	failure := errors.New("version lookup failed")
	m.load = func(context.Context, string) ([]openai.SkillVersion, error) { return nil, failure }
	m.Update(press(m, tea.KeyEnter)())
	require.ErrorIs(t, m.err, failure)
	require.True(t, m.done)
	require.False(t, m.confirmed)
}

func TestUsePickerLayout(t *testing.T) {
	for _, size := range [][2]int{{36, 10}, {36, 13}, {40, 16}, {80, 24}, {120, 32}} {
		m := testUsePicker(t)
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		m.catalog[0].Name = "Notes\x1b[2J\u202e" + strings.Repeat("界", 60)
		check := func() string {
			t.Helper()
			view := m.View()
			require.False(t, view.AltScreen)
			require.NotContains(t, view.Content, "\x1b")
			require.NotContains(t, view.Content, "\u202e")
			lines := strings.Split(view.Content, "\n")
			require.Less(t, len(lines), size[1], view.Content)
			for _, line := range lines {
				require.Less(t, ansi.StringWidth(line), size[0], view.Content)
			}
			if m.step == enterTask || m.step == chooseSkill {
				require.NotNil(t, view.Cursor)
				require.Less(t, view.Cursor.X, size[0])
				require.Greater(t, view.Cursor.Y, 0)
			}
			return view.Content
		}
		check()
		m.Update(press(m, tea.KeyEnter)())
		check()
		press(m, tea.KeyEnter)
		require.Contains(t, check(), "The CLI asks the model")
		m.Update(tea.PasteMsg{Content: strings.Repeat("界", 250) + "\n\x1b[2JEND"})
		require.Contains(t, check(), "END")
		press(m, tea.KeyTab)
		require.Contains(t, check(), "Hosted Shell")
		require.Contains(t, check(), "[Yes]")
		for range 100 {
			press(m, tea.KeyDown)
		}
		// An unbroken task may wrap inside the final word. Check its actual
		// suffix across terminal rows, including the escaped control sequence.
		tail := strings.NewReplacer("│", "", " ", "", "\n", "").Replace(check())
		require.Contains(t, tail, `\n\u001b[2JEND`)
		m.Update(tea.KeyPressMsg{Code: 'g', Mod: tea.ModCtrl})
		check()
	}
}
