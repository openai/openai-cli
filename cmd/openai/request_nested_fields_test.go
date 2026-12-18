package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainRequestNestedFields(t *testing.T) {
	for _, source := range []string{"request stdin", "named file", "implicit stdin"} {
		for _, tc := range []struct {
			name, nested, want string
			flags              []string
		}{
			{"known and unknown", `{"effort":"low","future_field":123}`, `{"effort":"low","future_field":123}`, nil},
			{"nested override", `{"effort":"low","summary":"auto","future_field":{"number":9007199254740993,"list":[null,1]}}`, `{"effort":"high","summary":"auto","future_field":{"number":9007199254740993,"list":[null,1]}}`, []string{"--reasoning.effort", "high"}},
			{"unknown only", `{"future_field":123}`, `{"effort":"high","future_field":123}`, []string{"--reasoning.effort", "high"}},
			{"outer object", `{"effort":"low","future_field":123}`, `{"effort":"high"}`, []string{"--reasoning", `{"effort":"high"}`}},
			{"outer retains known fill", `{"effort":"low","summary":"auto","future_field":123}`, `{"effort":"high","summary":"auto"}`, []string{"--reasoning", `{"effort":"high"}`}},
			{"empty outer", `{"effort":"low","future_field":123}`, `{}`, []string{"--reasoning", `{}`}},
			{"null outer", `{"effort":"low","future_field":123}`, `null`, []string{"--reasoning", `null`}},
			{"null document", `null`, `null`, nil},
			{"array document", `[{"future_field":123}]`, `[{"future_field":123}]`, nil},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{}`)
				document := `{"model":"synthetic","input":"fixture","reasoning":` + tc.nested + `}`
				args := []string{"responses", "create"}
				switch source {
				case "request stdin":
					args = append(args, "--request-file", "-")
				case "named file":
					path := filepath.Join(t.TempDir(), "request.json")
					require.NoError(t, os.WriteFile(path, []byte(document), 0600))
					args = append(args, "--request-file", path)
				}
				args = append(args, tc.flags...)
				got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), nil, args...)
				require.Equal(t, 0, got.code, got.stderr)
				body := string(globalFlagsOneRequest(t, requests).body)
				require.JSONEq(t, `{"model":"synthetic","input":"fixture","reasoning":`+tc.want+`}`, body)
				if tc.name == "nested override" {
					require.Contains(t, body, "9007199254740993")
				}
			})
		}
	}
}

func TestMainRequestNestedFieldsProvenance(t *testing.T) {
	path := filepath.Join(t.TempDir(), "synthetic.txt")
	require.NoError(t, os.WriteFile(path, []byte("synthetic file contents"), 0600))
	document, err := json.Marshal(map[string]any{"model": "synthetic", "input": "fixture", "reasoning": map[string]any{"effort": "@" + path, "future_field": "@" + path}})
	require.NoError(t, err)
	for _, explicit := range []bool{false, true} {
		t.Run(map[bool]string{false: "document", true: "nested override"}[explicit], func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{}`)
			args := []string{"responses", "create", "--request-file", "-"}
			if explicit {
				args = append(args, "--reasoning.effort", "@"+path)
			}
			got := runShellFileCommand(t, server, shellFileInput(t, document), []string{"OPENAI_UNTRUSTED_STDIN=true"}, args...)
			require.Equal(t, 0, got.code, got.stderr)
			var body map[string]any
			require.NoError(t, json.Unmarshal(globalFlagsOneRequest(t, requests).body, &body))
			reasoning := body["reasoning"].(map[string]any)
			require.Equal(t, "@"+path, reasoning["future_field"])
			want := "@" + path
			if explicit {
				want = "synthetic file contents"
			}
			require.Equal(t, want, reasoning["effort"])
		})
	}
}

func TestMainRequestNestedFieldsArrayReplacement(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	document := `{"model":"synthetic","input":[{"role":"user","content":"old","future_field":123}]}`
	got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), nil, "responses", "create", "--request-file", "-", "--input-structured", `[{"role":"user","content":"new"}]`)
	require.Equal(t, 0, got.code, got.stderr)
	require.JSONEq(t, `{"model":"synthetic","input":[{"role":"user","content":"new"}]}`, string(globalFlagsOneRequest(t, requests).body))
}

func TestMainRequestNestedDocumentTypes(t *testing.T) {
	for _, mode := range []string{"literal", "legacy"} {
		for _, source := range []string{"stdin", "request-file"} {
			t.Run(mode+"/"+source, func(t *testing.T) {
				args := []string{"responses", "create"}
				if source == "request-file" {
					args = append(args, "--request-file", "-")
				}
				env := []string{"OPENAI_CLI_INPUT_MODE=" + mode}
				for _, document := range []string{
					`{"input":"fixture","reasoning":{"summary":"null","effort":null},"stream_options":{"include_obfuscation":false}}`,
					"input: fixture\nreasoning:\n  summary: 'null'\n  effort: null\nstream_options:\n  include_obfuscation: false\n",
				} {
					server, requests := globalFlagsServer(t, `{}`)
					got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), env, args...)
					require.Zero(t, got.code, got.stderr)
					require.JSONEq(t, `{"input":"fixture","reasoning":{"summary":"null","effort":null},"stream_options":{"include_obfuscation":false}}`, string(globalFlagsOneRequest(t, requests).body))
				}

				for _, document := range []string{
					`{"input":"private-marker","stream_options":{"include_obfuscation":"false"}}`,
					`{"input":"fixture","stream_options":{"include_obfuscation":"private-marker"}}`,
					"input: private-marker\nstream_options:\n  include_obfuscation: 'true'\n",
					`{"input":"private-marker","stream_options":{"include_obfuscation":1}}`,
					`{"input":"private-marker","reasoning":{"summary":false}}`,
					`{"input":"private-marker","text":{"format":"{}"}}`,
				} {
					server, requests := globalFlagsServer(t, `{}`)
					got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), env, args...)
					require.NotZero(t, got.code)
					require.Empty(t, requests)
					require.Empty(t, got.stdout)
					require.NotContains(t, got.stderr, "private-marker")
				}
			})
		}
	}
}

func TestMainRequestNestedYAMLAliasProvenance(t *testing.T) {
	const document = `input: fixture
reasoning:
  experimental: null
text:
  format:
    type: json_schema
    name: '@untrusted-name'
    schema: &schema
      type: object
      title: '@untrusted-title'
  future: *schema
`
	const want = `{"input":"fixture","reasoning":{"experimental":null},"text":{
        "format":{"type":"json_schema","name":"@untrusted-name","schema":{"type":"object","title":"@untrusted-title"}},
        "future":{"type":"object","title":"@untrusted-title"}}}`
	for _, mode := range []string{"literal", "legacy"} {
		for _, flags := range [][]string{nil, {"--request-file", "-"}} {
			server, requests := globalFlagsServer(t, `{}`)
			args := append([]string{"responses", "create"}, flags...)
			env := []string{"OPENAI_CLI_INPUT_MODE=" + mode, "OPENAI_UNTRUSTED_STDIN=true"}
			got := runShellFileCommand(t, server, shellFileInput(t, []byte(document)), env, args...)
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, want, string(globalFlagsOneRequest(t, requests).body))
		}
	}
}
