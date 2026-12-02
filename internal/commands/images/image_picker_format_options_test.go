package images

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestStudioEditableTemplatesNeverSubmit(t *testing.T) {
	m := pickerForTest(t)
	for _, template := range m.studioChoices("template") {
		m.focus, m.page, m.field = "options", "choose", "template"
		m.activate(template)
		require.Equal(t, "prompt", m.focus)
		require.NotEmpty(t, m.settings.prompt)
		require.Equal(t, m.settings.prompt, string(m.draft))
		m.insertPrompt(" in winter")
		require.Contains(t, m.settings.prompt, " in winter")
		require.Empty(t, m.result.Args)
	}
	require.Len(t, m.studioChoices("template"), 6)
}

func TestStudioExtendedSettingsAndDraftRoundTrip(t *testing.T) {
	m := pickerForTest(t)
	path := pickerStatePath(t)
	m.field = "format"
	m.apply("svg")
	m.settings.SVGModel, m.settings.SVGEffort = "gpt-6-astra", "low"
	m.settings.Complexity = "high"
	require.Equal(t, "1", m.settings.count)
	require.JSONEq(t, `{"model":"gpt-6-astra","reasoning":{"effort":"low"}}`, pickerArg(t, m.settings.args(), "--svg"))
	require.NoError(t, saveImagePickerState(t.Context(), path, m.settings))
	actual, found, err := loadImagePickerState(t.Context(), path)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, m.settings, actual)
	var recipe map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(`{"complexity":"medium","svg":{"model":"gpt-6-sol","reasoning":{"effort":"high"}}}`), &recipe))
	actual.restoreStudioOptions(recipe)
	require.Equal(t, "gpt-6-sol", actual.SVGModel)
	require.Equal(t, "medium", actual.Complexity)
	m.apply("gif")
	require.Equal(t, "auto", m.settings.size)
	require.Empty(t, m.settings.SVGModel)
	m.settings.FrameCount, m.settings.FrameDuration = "3", "120"
	require.Equal(t, "3", pickerArg(t, m.settings.args(), "--frame-count"))
	require.True(t, m.settings.validStudioOptions())
	require.NoError(t, saveImagePickerState(t.Context(), path, m.settings))
	actual, _, err = loadImagePickerState(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, m.settings, actual)
	m.field = "model"
	m.apply("gpt-image-1-mini")
	require.Equal(t, "png", m.settings.format)
	require.Empty(t, m.settings.FrameCount)
	require.Empty(t, m.settings.Complexity)
}

func TestStudioTransparentBackgroundSavesPNGOverJPEGDraft(t *testing.T) {
	m := pickerForTest(t)
	path := pickerStatePath(t)
	m.field = "format"
	m.apply("jpeg")
	m.beginSetting("compression")
	m.insertSetting("75")
	pickerKey(m, tea.KeyEnter)
	require.Equal(t, "75", pickerArg(t, m.settings.args(), "--output-compression"))
	require.NoError(t, saveImagePickerState(t.Context(), path, m.settings))

	wantPrompt := m.settings.prompt + " at sunset"
	m.insertPrompt(" at sunset")
	m.field = "background"
	m.apply("transparent")
	var diagnostics bytes.Buffer
	require.True(t, saveImagePickerExitDraft(t.Context(), &diagnostics, path, m.settings), diagnostics.String())
	reopened, found, err := loadImagePickerState(t.Context(), path)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, wantPrompt, reopened.prompt)
	require.Equal(t, "transparent", reopened.background)
	require.Equal(t, "png", reopened.format)
	require.Empty(t, reopened.Compression)
	require.NotContains(t, reopened.args(), "--output-compression")
}

func TestStudioCustomDimensionsAndCancel(t *testing.T) {
	m := pickerForTest(t)
	m.settings.size = "1536x1024"
	m.activate(imagePickerRow{id: "dimensions"})
	m.activate(imagePickerRow{id: "link-size"})
	m.activate(imagePickerRow{id: "width"})
	m.settingInput.Clear()
	m.Update(tea.PasteMsg{Content: "1920"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "1920x1280", m.settings.size)
	require.True(t, m.settings.validStudioSize())
	m.activate(imagePickerRow{id: "width"})
	m.settingInput.Clear()
	m.Update(tea.PasteMsg{Content: "abcd"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "setting", m.focus)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	require.Equal(t, "1920x1280", m.settings.size)
	require.Empty(t, m.result.Args)
}

func TestStudioAnimationTimingAndAuthorEfforts(t *testing.T) {
	m := pickerForTest(t)
	m.settings.format = "gif"
	m.beginSetting("duration")
	m.insertSetting("19")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "setting", m.focus)
	m.settingInput.Clear()
	m.insertSetting("655351")
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	require.Equal(t, "655351", m.settings.FrameDuration)
	require.True(t, m.settings.validStudioOptions())

	m.settings.setStudioFormat("svg")
	m.settings.SVGModel = "gpt-6-astra"
	for _, choice := range m.studioChoices("svg-effort") {
		m.field = "svg-effort"
		m.applyStudioOption(choice.value)
		require.True(t, m.settings.validStudioOptions(), choice.value)
	}
	require.Len(t, m.studioChoices("svg-effort"), 8)
}

func TestStudioSVGOverridesPreserveOriginalValue(t *testing.T) {
	app := &cli.Command{Flags: []cli.Flag{&requestflag.Flag[map[string]any]{Name: "svg", BodyPath: "svg"}}}
	app.Action = func(ctx context.Context, c *cli.Command) error {
		before := requestflag.ExtractRequestContents(c)
		for range 2 {
			restore, err := setImagePickerFlag(c, "svg", `{"model":"gpt-6-sol","reasoning":{"effort":"high"}}`)
			require.NoError(t, err)
			require.Equal(t, "gpt-6-sol", requestflag.ExtractRequestContents(c).Body.(map[string]any)["svg"].(map[string]any)["model"])
			restore()
			require.Equal(t, before, requestflag.ExtractRequestContents(c))
		}
		return nil
	}
	require.NoError(t, app.Run(t.Context(), []string{"openai", "--svg", `{"model":"gpt-6-astra"}`}))
}
