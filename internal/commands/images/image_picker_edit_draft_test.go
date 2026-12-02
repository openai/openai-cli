package images

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/stretchr/testify/require"
)

func TestImagePickerRestoresEditIntentWithoutOpeningMissingInputs(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "state.json")
	m := pickerForTest(t)
	dir := t.TempDir()
	first, second := filepath.Join(dir, "unavailable-\xff.png"), filepath.Join(dir, "second.jpg")
	m.settings.editSources, m.settings.editMarkup = first+"\x00"+second, filepath.Join(dir, "markup.png")
	require.NoError(t, saveImagePickerState(ctx, path, m.settings))
	loaded, found, err := loadImagePickerState(ctx, path)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, m.settings, loaded)
	require.Equal(t, "edit", loaded.args()[1])
	require.Equal(t, []string{first, second}, loaded.attachments().sources)
	require.Error(t, verifyImagePickerInput(first, false))
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, bad := range []string{first + "\x00", "relative.jpg", strings.Repeat(first+"\x00", 16) + first} {
		updated := bytes.Replace(original, []byte(base64.StdEncoding.EncodeToString([]byte(m.settings.editSources))), []byte(base64.StdEncoding.EncodeToString([]byte(bad))), 1)
		_, valid := decodeImagePickerState(updated)
		require.False(t, valid)
	}
	originalSettings := m.settings
	for _, field := range []string{"edit_sources", "edit_markup"} {
		var record map[string]any
		require.NoError(t, json.Unmarshal(original, &record))
		record[field] = "%invalid"
		malformed, err := json.Marshal(record)
		require.NoError(t, err)
		_, valid := decodeImagePickerState(malformed)
		require.False(t, valid)
	}
	require.Equal(t, originalSettings, m.settings)
}

func TestStudioAttachmentEditorOwnsHistoryShortcut(t *testing.T) {
	m := &imagePicker{editSession: &attachmentSession{}}
	p := imagePickerInline{model: m, workspace: &imagePickerWorkspace{}}
	handled, cmd := p.updateWorkspace(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if handled || cmd != nil || p.workspace.history != nil {
		t.Fatal("History consumed an editor shortcut")
	}
	handled, cmd = p.updateWorkspace(tea.MouseWheelMsg{})
	if !handled || cmd != nil {
		t.Fatal("Gallery accepted mouse input while editing")
	}
}

func TestStudioEditFormatsAndFidelity(t *testing.T) {
	m := pickerForTest(t)
	m.settings.model = "gpt-image-2.6-sunburst"
	m.settings.setStudioFormat("svg")
	source := historyTestImage(t)
	require.NoError(t, m.setHistoryEditSource(source.Path))
	require.Equal(t, "png", m.settings.format)
	for _, option := range m.choices("format") {
		require.NotEqual(t, "svg", option.value)
	}
	require.Nil(t, m.settings.fidelityChoices())
	m.settings.model = "gpt-image-1.5"
	require.Equal(t, []string{"", "low", "high"}, m.settings.fidelityChoices())
	m.field = "fidelity"
	m.applyStudioOption("high")
	require.Contains(t, m.settings.args(), "--input-fidelity")
	path := filepath.Join(t.TempDir(), "draft")
	require.NoError(t, saveImagePickerState(t.Context(), path, m.settings))
	loaded, found, err := loadImagePickerState(t.Context(), path)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "high", loaded.Fidelity)
	m.settings.model = "gpt-image-1-mini"
	m.settings.normalizeStudioModel()
	require.Empty(t, m.settings.Fidelity)
	require.Equal(t, []string{"", "low"}, m.settings.fidelityChoices())
}

func TestStudioRestoresEditSourcesOnlyForOriginalConnection(t *testing.T) {
	m := pickerForTest(t)
	m.settings.editSources = "/previous/source.png"
	m.settings.editScope = "project-a"
	m.settings.prompt = "private draft"
	for _, scope := range []string{"", "project-b"} {
		got := restoreImagePickerDraft(imagePickerOptions{editScope: scope}, m.settings)
		require.Nil(t, got.initial)
		require.Empty(t, got.Prompt)
		require.Contains(t, got.initialNote, "another connection")
	}
	got := restoreImagePickerDraft(imagePickerOptions{editScope: "project-a"}, m.settings)
	require.Equal(t, m.settings, *got.initial)
	m.settings.editSources = ""
	got = restoreImagePickerDraft(imagePickerOptions{editScope: "project-b"}, m.settings)
	require.Equal(t, m.settings.prompt, got.Prompt)
}

func TestStudioMarkupRequiresCompatibleModel(t *testing.T) {
	m := pickerForTest(t)
	m.shell = "bash"
	m.settings.prompt = "Add a star"
	m.settings.editSources = filepath.Join(t.TempDir(), "source.png")
	m.settings.editMarkup = filepath.Join(t.TempDir(), "overlay.png")
	for _, model := range []string{"gpt-image-2", "gpt-image-2-2026-04-21", "gpt-image-1.5", "gpt-image-1-mini", "custom-image"} {
		m.field = "model"
		m.apply(model)
		for _, action := range []string{"generate", "print"} {
			require.Nil(t, m.activate(imagePickerRow{id: action}))
			require.Empty(t, m.result.Args)
			require.Equal(t, studioMarkupModelNote, m.note)
		}
		require.Equal(t, studioMarkupModelNote, m.commandText())
	}
	for _, model := range []string{"gpt-image-2.5-sunburst", "gpt-image-2.5-flare-2026-09-08", "gpt-image-2.6-flare"} {
		m.field = "model"
		m.apply(model)
		require.NotNil(t, m.activate(imagePickerRow{id: "print"}))
		require.Equal(t, m.settings.editMarkup, pickerArg(t, m.result.Args, "--markup"))
	}
	m.settings.editMarkup = ""
	m.field = "model"
	m.apply("gpt-image-1.5")
	require.NotNil(t, m.activate(imagePickerRow{id: "print"}))
	require.Equal(t, m.settings.editSources, pickerArg(t, m.result.Args, "--image"))
	require.NotContains(t, m.result.Args, "--markup")
}
