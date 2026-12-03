package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainDispatchInlineJSONReference(t *testing.T) {
	directory := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(directory, "fixture@leaf.txt"), nil, 0600))
	require.NoError(t, os.WriteFile(filepath.Join(directory, "notes!.txt"), nil, 0600))
	value := `{"first":"@already.txt","next":"@file://fixture@le`
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"second reference", []string{"responses", "create", "--metadata", value}, "!\"}\n=af.txt\n"},
		{"filename punctuation", []string{"responses", "create", "--metadata", `{"a":"@notes`}, "!\"}\n=\\u0021.txt\n"},
		{"assignment", []string{"responses", "create", "--metadata=" + value}, "!\"}\n=af.txt\n"},
		{"array value", []string{"responses", "create", "--metadata", `{"a":["@already.txt","@data://fixture@le`}, "!\"]}\n=af.txt\n"},
		{"exact", []string{"responses", "create", "--metadata", `{"a":"@fixture@leaf.txt`}, "!\"}\n=\n"},
		{"key", []string{"responses", "create", "--metadata", `{"a":"@already.txt","@fixture@le`}, ""},
		{"escaped at", []string{"responses", "create", "--metadata", `{"a":"\\@fixture@le`}, ""},
		{"literal text", []string{"responses", "create", "--input", value}, ""},
		{"structured input", []string{"responses", "create", "--input-structured", value}, ""},
		{"array element type", []string{"beta:threads", "create-and-run", "--thread.messages", `["@fixture@le`}, ""},
		{"complete operand", []string{"responses", "create", "--metadata", value + `"}`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := []string{"OPENAI_CLI_COMPLETION_JSON_CWD=" + directory, "OPENAI_CLI_COMPLETION_PRESERVE_WORDS=1"}
			check := runMainDispatchWithEnv(t, "bash", env, mainCompletionArgs("bash", tc.args...)...)
			require.Equal(t, mainDispatchResult{13, tc.want, ""}, check)
		})
	}
	// PowerShell accepts case differences. Replace the leaf with the existing
	// spelling so the resulting request also works on case-sensitive volumes.
	mixed := `{"a":"@earlier.txt","b":"@FiXtUrE@le`
	check := runMainDispatchWithEnv(t, "pwsh", []string{"OPENAI_CLI_COMPLETION_JSON_CWD=" + directory}, mainCompletionArgs("pwsh", "responses", "create", "--metadata", mixed)...)
	records := strings.Split(strings.TrimSpace(check.stdout), "\n")
	require.Equal(t, 13, check.code)
	require.Len(t, records, 2)
	var replacement string
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(records[1], "~")), &replacement))
	require.Equal(t, `{"a":"@earlier.txt","b":"@fixture@leaf.txt`, replacement)
	if runtime.GOOS == "windows" {
		for _, path := range []string{filepath.Join(directory, "fixture@le"), filepath.VolumeName(directory) + "fixture@le"} {
			name, err := json.Marshal("@" + path)
			require.NoError(t, err)
			operand := `{"ref":` + strings.TrimSuffix(string(name), `"`)
			env := []string{"OPENAI_CLI_COMPLETION_JSON_CWD=" + directory, "OPENAI_CLI_COMPLETION_PRESERVE_WORDS=1"}
			check := runMainDispatchWithEnv(t, "pwsh", env, mainCompletionArgs("pwsh", "responses", "create", "--metadata", operand)...)
			require.Equal(t, mainDispatchResult{13, "!\"}\n=af.txt\n", ""}, check)
		}
	}
	legacy := runMainDispatch(t, "bash", mainCompletionArgs("bash", "responses", "create", "--metadata", value)...)
	require.Equal(t, mainDispatchResult{11, "", ""}, legacy)
}
