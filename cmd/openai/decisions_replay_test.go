package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const decisionPNG = "data:image/png;base64,..."

func TestMainDecisionsImageHelp(t *testing.T) {
	brief := runMainDispatch(t, "bash", "openai", "decisions", "create", "--help")
	require.Zero(t, brief.code, brief.stderr)
	require.Contains(t, brief.stdout, "--image")

	detail := runMainDispatch(t, "bash", "openai", "decisions", "create", "-h", "--image")
	require.Zero(t, detail.code, detail.stderr)
	require.Contains(t, detail.stdout, "--image=PATH")
	require.Contains(t, detail.stdout, "--request-file")
}

func TestMainDecisionsReplayImages(t *testing.T) {
	// Questions deliberately come first in the source. Resolve input images first.
	const body = `{
		"model":"from-export",
		"questions":[
			{"name":"shape","type":"choice","instructions":[
				{"type":"input_text","text":"@-"},
				{"type":"input_image","image_url":"data:image/png;base64,..."}
			],"choices":[{"value":"Square"},{"value":"Circle"}]},
			{"name":"color","type":"predicate","instructions":"@red"},
			{"name":"contrast","type":"score","instructions":"Contrast?","levels":[{"label":"Low"},{"label":"High"}]}
		],
		"input":[{"role":"user","content":[
			{"type":"input_image","image_url":"https://example.invalid/photo.png"},
			{"type":"input_image","image_url":"data:image/png;base64,AAAA"},
			{"type":"input_image","image_url":"data:image\/png;base64,...","detail":"low"},
			{"type":"input_text","text":"data:image/png;base64,..."},
			{"type":"input_json","data":{"x":0.12345678901234567890123,"image_url":"data:image/png;base64,..."}},
			{"type":"input_image","image_url":"data:image/png;base64,..."}
		]}]
	}`
	const response = `{"answers":[{"type":"choice","choice":"Square"},{"type":"predicate","probability":1},{"type":"score","score":0.99}]}`
	dir := t.TempDir()
	path := filepath.Join(dir, "saved request.json")
	require.NoError(t, os.WriteFile(path, []byte(body), 0600))
	args := []string{"decisions", "create", "--request-file", path, "--model", "from-flag"}
	var want []string
	for _, name := range []string{"first, input.png", "second.png", "question.png"} {
		// A distinct synthetic suffix exercises exact byte selection after signature detection.
		image := []byte("\x89PNG\r\n\x1a\n" + name)
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, image, 0600))
		args = append(args, "--image", p)
		want = append(want, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(image))
	}
	server, requests := globalFlagsServer(t, response)
	stdin := shellFileInput(t, []byte("unrelated"))
	got := runShellFileCommand(t, server, stdin, []string{"OPENAI_UNTRUSTED_STDIN=false"}, args...)
	require.Equal(t, 0, got.code, got.stderr)
	require.Empty(t, got.stderr)
	require.JSONEq(t, response, got.stdout)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, http.MethodPost, req.method)
	require.Equal(t, "/decisions", req.path)
	for i, key := range []string{"input.0.content.2.image_url", "input.0.content.5.image_url", "questions.0.instructions.1.image_url"} {
		require.Equal(t, want[i], gjson.GetBytes(req.body, key).String())
	}
	require.Equal(t, "from-flag", gjson.GetBytes(req.body, "model").String())
	require.Equal(t, "0.12345678901234567890123", gjson.GetBytes(req.body, "input.0.content.4.data.x").Raw)
	require.Equal(t, "@-", gjson.GetBytes(req.body, "questions.0.instructions.0.text").String())
	require.Equal(t, "@red", gjson.GetBytes(req.body, "questions.1.instructions").String())
	require.Equal(t, "low", gjson.GetBytes(req.body, "input.0.content.2.detail").String())
	require.Equal(t, "https://example.invalid/photo.png", gjson.GetBytes(req.body, "input.0.content.0.image_url").String())
	require.Equal(t, "data:image/png;base64,AAAA", gjson.GetBytes(req.body, "input.0.content.1.image_url").String())
	require.Equal(t, decisionPNG, gjson.GetBytes(req.body, "input.0.content.3.text").String())
	require.Equal(t, decisionPNG, gjson.GetBytes(req.body, "input.0.content.4.data.image_url").String())
	left, err := io.ReadAll(stdin)
	require.NoError(t, err)
	require.Equal(t, "unrelated", string(left))
	original, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, body, string(original))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 4)
}

func TestMainDecisionsReplayImageTypes(t *testing.T) {
	for _, tc := range []struct{ kind, signature string }{
		{"jpeg", "\xff\xd8\xff"},
		{"webp", "RIFF\x10\x00\x00\x00WEBPVP8 "},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			// Match the exported media type against the bytes, without relying on the extension.
			path := filepath.Join(t.TempDir(), "original")
			require.NoError(t, os.WriteFile(path, []byte(tc.signature), 0600))
			prefix := "data:image/" + tc.kind + ";base64,"
			doc := `{"model":"m","input":"compare","questions":[{"type":"predicate","instructions":[{"type":"input_image","image_url":"` + prefix + `..."}]}]}`
			server, requests := globalFlagsServer(t, `{"answers":[]}`)
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(doc)), nil,
				"decisions", "create", "--request-file", "-", "--image", path)
			require.Zero(t, got.code, got.stderr)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, prefix+base64.StdEncoding.EncodeToString([]byte(tc.signature)),
				gjson.GetBytes(req.body, "questions.0.instructions.0.image_url").String())
		})
	}
}

func TestMainDecisionsReplayLiteralValues(t *testing.T) {
	local := filepath.Join(t.TempDir(), "private.txt")
	require.NoError(t, os.WriteFile(local, []byte("not part of the export"), 0600))
	body, err := json.Marshal(map[string]any{
		"model": "gpt-6-luna", "input": "@" + local,
		"questions": []any{map[string]any{"type": "predicate", "instructions": "@-"}},
	})
	require.NoError(t, err)
	for _, tc := range []struct {
		name        string
		args        []string
		input, want string
	}{
		{"literal JSON", nil, string(body), string(body)},
		{"explicit flag", []string{"--input", "@" + local}, string(body),
			`{"model":"gpt-6-luna","input":"not part of the export","questions":[{"type":"predicate","instructions":"@-"}]}`},
		{"YAML", nil, "model: m\ninput: '@ticket'\nquestions:\n  - type: predicate\n    instructions: 'Damaged?'\n",
			`{"model":"m","input":"@ticket","questions":[{"type":"predicate","instructions":"Damaged?"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{"answers":[]}`)
			args := append([]string{"decisions", "create", "--request-file", "-"}, tc.args...)
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.input)), nil, args...)
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, tc.want, string(globalFlagsOneRequest(t, requests).body))
		})
	}
}

func TestMainDecisionsReplayRejectsBeforeDispatch(t *testing.T) {
	const body = `{"model":"m","input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,..."}]}],"questions":[{"type":"predicate","instructions":"synthetic-private"}]}`
	dir := t.TempDir()
	image := filepath.Join(dir, "synthetic-private.png")
	missing := filepath.Join(dir, "synthetic-private-missing")
	require.NoError(t, os.WriteFile(image, []byte("\x89PNG\r\n\x1a\nsynthetic-private"), 0600))
	for _, tc := range []struct {
		name, doc  string
		paths      []string
		diagnostic string
	}{
		{"missing image", body, nil, "--image"},
		{"too many images", body, []string{image, missing}, "Expected 1, got 2"},
		{"unreadable", body, []string{missing}, "--image 1"},
		{"directory", body, []string{dir}, "--image 1"},
		{"wrong type", strings.Replace(body, "image/png", "image/jpeg", 1), []string{image}, "--image 1"},
		{"no placeholder", strings.Replace(body, decisionPNG, "https://example.invalid/;base64,...", 1), []string{image}, "Remove --image"},
		{"duplicate", strings.Replace(body, "\"model\":", "\"model\":\"duplicate\",\"model\":", 1), []string{image}, "--request-file"},
		{"second file fails", strings.Replace(body, "\"synthetic-private\"", "[{\"type\":\"input_image\",\"image_url\":\""+decisionPNG+"\"}]", 1), []string{image, missing}, "--image 2"},
		{"no request file", "", []string{image}, "--request-file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, "{}")
			args := []string{"decisions", "create"}
			if tc.doc != "" {
				args = append(args, "--request-file", "-")
			}
			for _, p := range tc.paths {
				args = append(args, "--image", p)
			}
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.doc)), nil, args...)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Empty(t, requests)
			require.NotContains(t, got.stderr, "synthetic-private")
			require.NotContains(t, got.stderr, dir)
			require.Contains(t, got.stderr, tc.diagnostic)
		})
	}
}
