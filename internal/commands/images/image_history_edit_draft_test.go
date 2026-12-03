package images

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImageHistoryRestoresOriginalEditOrKeepsPreviousDraft(t *testing.T) {
	m := pickerForTest(t)
	source, other, markup, result := historyTestImage(t), historyTestImage(t), historyTestImage(t), historyTestImage(t)
	raw := func(value any) json.RawMessage {
		b, err := json.Marshal(value)
		require.NoError(t, err)
		return b
	}
	edit := imageHistoryEntry{Operation: "edit", Files: []imageHistoryFile{result}, Request: map[string]json.RawMessage{
		"image": raw([]string{source.Path, other.Path}), "markup": raw(markup.Path), "prompt": raw("edit both"),
	}}
	require.NoError(t, m.restoreHistoryDraft(edit))
	require.Equal(t, []string{source.Path, other.Path}, m.settings.attachments().sources)
	require.Equal(t, markup.Path, m.settings.editMarkup)
	require.Equal(t, "edit both", string(m.draft))
	require.Equal(t, "edit", m.settings.args()[1])
	require.Empty(t, m.result.Args)
	withFidelity := edit
	withFidelity.Request = maps.Clone(edit.Request)
	withFidelity.Request["model"] = raw("gpt-image-1.5")
	withFidelity.Request["input_fidelity"] = raw("high")
	require.NoError(t, m.restoreHistoryDraft(withFidelity))
	require.Equal(t, "high", m.settings.Fidelity)
	draft := m.settings
	for _, test := range []struct {
		name   string
		mutate func(*imageHistoryEntry)
	}{
		{"partial", func(e *imageHistoryEntry) { e.IncompleteRecipe = true }},
		{"missing source", func(e *imageHistoryEntry) {
			e.Request["image"] = raw([]string{source.Path, filepath.Join(t.TempDir(), "missing.png")})
		}},
		{"remote", func(e *imageHistoryEntry) {
			e.Request["images"] = raw([]map[string]string{{"file_id": "file-example"}})
		}},
		{"source text", func(e *imageHistoryEntry) { e.Request["image"] = raw("photo.png") }},
		{"missing markup", func(e *imageHistoryEntry) { e.Request["markup"] = raw(filepath.Join(t.TempDir(), "missing.png")) }},
		{"mask", func(e *imageHistoryEntry) { e.Request["mask"] = raw(source.Path) }},
		{"variation", func(e *imageHistoryEntry) { e.Operation = "create-variation" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			invalid := edit
			invalid.Request = maps.Clone(edit.Request)
			test.mutate(&invalid)
			h := &imageHistoryPanel{mode: "list"}
			h.setEntries([]imageHistoryEntry{invalid})
			p := imagePickerInline{model: m, workspace: &imagePickerWorkspace{history: h}}
			handled, cmd := p.historyKey("r")
			require.True(t, handled)
			require.Nil(t, cmd)
			require.Same(t, h, p.workspace.history)
			require.Contains(t, h.notice, "saved result")
			require.Equal(t, draft, m.settings)
			require.Equal(t, draft.prompt, string(m.draft))
			require.Empty(t, m.result.Args)
		})
	}
	require.NoError(t, m.stageHistoryOutput(result.Path))
	require.Equal(t, []string{result.Path}, m.settings.attachments().sources)
	require.Empty(t, m.settings.editMarkup)
	require.Empty(t, m.result.Args)
}
