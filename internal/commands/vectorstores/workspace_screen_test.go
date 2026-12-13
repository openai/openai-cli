package vectorstores

import (
	"context"
	"io"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/stretchr/testify/require"
)

type screenWriteProbe struct{ fail bool }

func (p *screenWriteProbe) WriteContext(_ context.Context, frame []byte) (int, error) {
	if p.fail {
		return 0, io.ErrClosedPipe
	}
	return len(frame), nil
}

func TestScreenCleanupTracksAcknowledgedTransitions(t *testing.T) {
	for _, tc := range []struct {
		name, data             string
		initial, fail, restore bool
	}{
		{"inline", ansi.RequestModeAltScreenSaveCursor + "\rtext", false, false, false},
		{"enter", ansi.SetModeAltScreenSaveCursor, false, false, true},
		{"partial enter", ansi.SetModeAltScreenSaveCursor, false, true, true},
		{"leave", ansi.ResetModeAltScreenSaveCursor, true, false, false},
		{"partial leave", ansi.ResetModeAltScreenSaveCursor, true, true, true},
		{"enter then leave", ansi.SetModeAltScreenSaveCursor + ansi.ResetModeAltScreenSaveCursor, false, false, false},
		{"leave then enter", ansi.ResetModeAltScreenSaveCursor + ansi.SetModeAltScreenSaveCursor, true, false, true},
		{"partial transitions", ansi.SetModeAltScreenSaveCursor + ansi.ResetModeAltScreenSaveCursor, false, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := workspaceScreenOutput{FrameOutput: &screenWriteProbe{fail: tc.fail}, mayBeAlternate: tc.initial}
			_, err := out.WriteContext(t.Context(), []byte(tc.data))
			require.Equal(t, tc.fail, err != nil)
			require.Equal(t, tc.restore, out.mayBeAlternate)
			p := workspaceInline{modesActive: true, started: true}
			got := p.close(out.mayBeAlternate)
			require.Equal(t, tc.restore, strings.Contains(got, ansi.ResetModeAltScreenSaveCursor))
			if tc.restore {
				require.Less(t, strings.Index(got, ansi.ResetModeAltScreenSaveCursor), strings.Index(got, ansi.EraseScreenBelow))
			}
			require.Empty(t, p.close(out.mayBeAlternate))
		})
	}
}

// Simulate the painter draining its queued frame immediately when it receives a control.
type screenSwitchProbe struct{ pending, atSwitch, control string }

func (p *screenSwitchProbe) Frame(frame string) { p.pending = frame }
func (p *screenSwitchProbe) Control(control string) {
	p.atSwitch, p.pending, p.control = p.pending, "", control
}

func TestScreenSwitchDropsPreviousBuffersQueuedFrame(t *testing.T) {
	probe := &screenSwitchProbe{}
	m := modelForTest(t, modelService{})
	p := workspaceInline{painter: probe, model: m}
	p.paintFrame("compact", 60)
	require.Empty(t, probe.control)
	require.Contains(t, probe.pending, "compact")
	m.fullScreen = true
	p.paintFrame("expanded", 60)
	require.Empty(t, probe.atSwitch)
	require.Equal(t, ansi.SetModeAltScreenSaveCursor, probe.control)
	require.True(t, strings.HasPrefix(probe.pending, ansi.CursorHomePosition))
	m.fullScreen = false
	p.paintFrame("compact", 60)
	require.Empty(t, probe.atSwitch)
	require.Equal(t, ansi.ResetModeAltScreenSaveCursor, probe.control)
	require.NotContains(t, probe.pending, ansi.CursorHomePosition)
}

func TestScreenRespectsCallersAlternateBuffer(t *testing.T) {
	m := modelForTest(t, modelService{})
	m.fullScreen = true
	probe := &screenSwitchProbe{}
	p := workspaceInline{model: m, painter: probe, modesActive: true}
	p.paintFrame("expanded", 60) // The startup report can arrive after the first toggle.
	require.Equal(t, ansi.SetModeAltScreenSaveCursor, probe.control)
	p.Update(tea.ModeReportMsg{Mode: ansi.ModeAltScreenSaveCursor, Value: ansi.ModeSet})
	require.False(t, m.fullScreen)
	require.True(t, p.alternateUnavailable)
	require.Contains(t, m.note, "Full screen is unavailable")
	p.Update(tea.ModeReportMsg{Mode: ansi.ModeAltScreenSaveCursor, Value: ansi.ModeReset})
	p.paintFrame("compact", 60)
	require.NotEqual(t, ansi.ResetModeAltScreenSaveCursor, probe.control)
	require.NotContains(t, probe.pending, ansi.CursorHomePosition)
	require.NotContains(t, p.close(true), ansi.ResetModeAltScreenSaveCursor)
}

func TestExpandedStartupWaitsForAlternateScreenReport(t *testing.T) {
	m := modelForTest(t, modelService{})
	m.fullScreen = true
	probe := &screenSwitchProbe{}
	p := workspaceInline{model: m, painter: probe, modesActive: true}
	p.Update(tea.ModeReportMsg{Mode: ansi.ModeAutoWrap, Value: ansi.ModeSet})
	require.False(t, p.started)
	require.Empty(t, probe.control)

	p.Update(tea.ModeReportMsg{Mode: ansi.ModeAltScreenSaveCursor, Value: ansi.ModeSet})
	require.False(t, m.fullScreen)
	require.True(t, p.alternateUnavailable)
	require.Empty(t, probe.control)
	require.Empty(t, probe.pending)
}

type screenQueueProbe struct{ controls, frame string }

func (p *screenQueueProbe) Control(data string) { p.controls += data }
func (p *screenQueueProbe) Frame(data string)   { p.frame = data }

func TestAppleWorkspaceCoalescedStartupRestoresFullScreen(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("KITTY_WINDOW_ID", "")
	pending := &screenQueueProbe{}
	m := modelForTest(t, modelService{})
	m.width, m.height, m.fullScreen = 100, 25, true
	p := workspaceInline{model: m, painter: pending}
	p.Init()
	require.Contains(t, pending.controls+pending.frame, ansi.RequestCursorPositionReport)
	// Let startup time out before the painter drains the wrap probe.
	p.start()
	p.paintFrame("expanded", m.width)
	require.Contains(t, pending.controls, ansi.SetModeAltScreenSaveCursor)

	screen := workspaceScreenOutput{FrameOutput: &screenWriteProbe{}}
	_, err := screen.WriteContext(t.Context(), []byte(pending.controls+pending.frame))
	require.NoError(t, err)
	require.Contains(t, p.close(screen.mayBeAlternate), ansi.ResetModeAltScreenSaveCursor)
	require.NotContains(t, pending.controls+pending.frame, ansi.RequestCursorPositionReport)
}

func TestWorkspaceStartupModeQueries(t *testing.T) {
	for _, tc := range []struct {
		name, program, kitty string
		apple                bool
	}{
		{"Apple Terminal", "Apple_Terminal", "", true},
		{"iTerm", "iTerm.app", "", false},
		{"Kitty with inherited environment", "Apple_Terminal", "1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TERM_PROGRAM", tc.program)
			t.Setenv("KITTY_WINDOW_ID", tc.kitty)
			m := modelForTest(t, modelService{})
			m.width, m.height, m.color = 120, 30, true
			probe := &screenSwitchProbe{}
			p := workspaceInline{model: m, painter: probe}
			p.Init()
			require.Contains(t, probe.control, ansi.SetModeBracketedPaste)
			require.Contains(t, probe.control, ansi.RequestBackgroundColor)
			if tc.apple {
				startup := probe.control + probe.pending
				require.NotContains(t, startup, ansi.RequestModeAutoWrap)
				require.NotContains(t, startup, ansi.RequestModeAltScreenSaveCursor)
				require.Contains(t, probe.pending, ansi.RequestCursorPositionReport)
				require.NotContains(t, probe.control, "\r")
			} else {
				require.Contains(t, probe.control, ansi.RequestModeAutoWrap)
				require.Contains(t, probe.control, ansi.RequestModeAltScreenSaveCursor)
				require.NotContains(t, probe.control, ansi.RequestCursorPositionReport)
			}
		})
	}
}

func TestAppleWorkspaceWrapping(t *testing.T) {
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("KITTY_WINDOW_ID", "")
	for _, tc := range []struct {
		name               string
		column, width      int
		hardLines, restore bool
	}{
		{"enabled", 1, 120, false, false},
		{"disabled", 119, 120, false, true},
		{"no reply", -1, 120, true, false},
		{"unexpected position", 10, 120, true, false},
		{"resized", 119, 90, true, false},
		{"too narrow", -1, 2, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelForTest(t, modelService{})
			m.width, m.height, m.color = 120, 30, false
			if tc.width < 3 {
				m.width = tc.width
			}
			probe := &screenSwitchProbe{}
			p := workspaceInline{model: m, painter: probe}
			p.Init()
			require.NotContains(t, probe.control, ansi.RequestBackgroundColor)
			require.Equal(t, tc.width >= 3, strings.Contains(probe.pending, ansi.RequestCursorPositionReport))
			p.Update(tea.ModeReportMsg{Mode: ansi.ModeAutoWrap, Value: ansi.ModeReset})
			require.False(t, p.started)
			m.width = tc.width
			if tc.column >= 0 {
				p.observeWrap(tea.CursorPositionMsg{X: tc.column, Y: 4})
			}
			p.start()
			require.Equal(t, tc.restore, strings.Contains(probe.control, ansi.SetModeAutoWrap))
			p.paintFrame("one\ntwo", m.width)
			require.Equal(t, tc.hardLines, strings.Contains(probe.pending, "\r\n"))
			require.Equal(t, tc.restore, strings.Contains(p.close(false), ansi.ResetModeAutoWrap))
		})
	}
}
