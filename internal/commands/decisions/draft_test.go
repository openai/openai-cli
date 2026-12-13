package decisions

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const ticket = `{"model":"m","input":[{"role":"user","content":[{"type":"input_text","text":"@receipt"}]}],"questions":[
 {"type":"choice","instructions":[{"type":"input_text","text":"@-"}],"choices":[{"value":"A","description":""},{"value":"B"}]},
 {"type":"predicate","instructions":"Is it red?","name":"red"},
 {"type":"score","instructions":"How urgent?","levels":[{"label":"low"},{"label":"high","description":"Immediate"}]}]}`

func testDraft(t *testing.T, body string) draft {
	t.Helper()
	var data map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &data))
	d, err := parseDraft(data)
	require.NoError(t, err)
	return d
}

func TestDraftRoundTrip(t *testing.T) {
	_, err := loadDraft(t.Context(), "-")
	require.ErrorContains(t, err, "./-")
	for _, body := range []string{ticket, `{"model":"m","input":"@in","questions":[{"type":"predicate","instructions":"@q"}]}`, strings.Replace(ticket, `[{"type":"input_text","text":"@receipt"}]`, `"@receipt"`, 1)} {
		d := testDraft(t, body)
		got, err := d.request(false)
		require.NoError(t, err)
		require.JSONEq(t, body, string(got))
	}
	path := filepath.Join(t.TempDir(), "export.yaml")
	raw := []byte("model: m\ninput: '@receipt'\nquestions:\n  - type: predicate\n    instructions: 'Is it red?'\n")
	require.NoError(t, os.WriteFile(path, raw, 0600))
	d, err := loadDraft(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, "@receipt", d.input.text)
	require.Contains(t, d.replayCommand(), "--request-file ")
	d.input.text = "other"
	after, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, raw, after)
}

func TestDraftRejectsUnsupportedFieldsWithoutDroppingData(t *testing.T) {
	for _, bad := range []string{
		strings.Replace(ticket, `"model"`, `"cache":false,"model"`, 1),
		strings.Replace(ticket, `"user"`, `"assistant"`, 1),
		strings.Replace(ticket, `"value":"A"`, `"value":true`, 1),
		strings.Replace(ticket, `"name":"red"`, `"name":"red","other":null`, 1),
		strings.Replace(ticket, `"label":"high"`, `"label":"high","extra":0`, 1),
		strings.Replace(ticket, `"type":"input_text","text":"@receipt"`, `"type":"input_image","image_url":"https://example.invalid/private"`, 1),
	} {
		var data map[string]any
		require.NoError(t, json.Unmarshal([]byte(bad), &data))
		_, err := parseDraft(data)
		require.ErrorIs(t, err, unsupported)
	}
}

func TestDraftSnapshotsAndReplay(t *testing.T) {
	const image = `{"type":"input_image","image_url":"data:image/png;base64,..."}`
	body := strings.Replace(ticket, `"@receipt"}`, `"@receipt"},`+image, 1)
	body = strings.Replace(body, `"@-"}`, `"@-"},`+image, 1)
	pages := []requestPage{{d: testDraft(t, body)}}
	d := &pages[0].d
	require.ErrorContains(t, d.validate(), "image 1")
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"input, 1.png", "second.png"} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(path, []byte("\x89PNG\r\n\x1a\n"+name), 0600))
		paths = append(paths, path)
	}
	require.NoError(t, attachPaths(t.Context(), pages, paths[:1]))
	require.ErrorContains(t, d.validate(), "image 2")
	require.NoError(t, attachPaths(t.Context(), pages, paths[1:]))
	require.ErrorContains(t, attachPaths(t.Context(), pages, paths), "Too many")
	for i, a := range d.slots() {
		require.Equal(t, paths[i], a.path)
		require.NoError(t, os.WriteFile(paths[i], []byte("changed"), 0600))
		require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n"+filepath.Base(paths[i]))), a.url)
	}
	snapshot, err := d.request(false)
	require.NoError(t, err)
	require.NotContains(t, string(snapshot), "base64,...")
	placeholders, err := d.request(true)
	require.NoError(t, err)
	require.JSONEq(t, body, string(placeholders))
	d.invocation = "'/custom path/openai'"
	cmd := d.replayCommand()
	require.Contains(t, cmd, "| '/custom path/openai' decisions create --request-file -")
	require.Equal(t, 2, strings.Count(cmd, "--playground-image"))
	require.Contains(t, cmd, "base64,...")
	require.NotContains(t, cmd, "iVBOR")
	var a attachment
	err = a.attach(t.Context(), paths[0])
	require.Error(t, err)
	require.NotContains(t, err.Error(), dir)
}

func TestDraftSchemaLimits(t *testing.T) {
	d := testDraft(t, ticket)
	q := &d.questions[0]
	q.options[1].label = "A"
	require.ErrorContains(t, d.validate(), "unique")
	q.options = make([]option, 256)
	require.ErrorContains(t, d.validate(), "255")
	q.kind = "score"
	q.options = q.options[:11]
	require.ErrorContains(t, d.validate(), "10 levels")
	q.options = q.options[:10]
	for i := range q.options {
		q.options[i].label = string(rune('a' + i))
	}
	require.NoError(t, d.validate())
}
