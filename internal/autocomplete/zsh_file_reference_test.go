package autocomplete

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestZshFileReferencesWithoutRegexModule(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("Zsh is unavailable")
	}
	adapter, err := shellCompletions[CompletionStyleZsh](&cli.Command{}, "openai")
	require.NoError(t, err)
	const setup = `
zmodload zsh/parameter || exit 1
module_path=()
compdef() { :; }
openai() { return 11; }
compset() { print -r -- "$@"; }
_files() { print -r -- files; }
`
	const complete = `
for cur in '@fixture' '@file://fixture' '@data://fixture' 'literal @first@file://fixture'; do
  words=(openai responses create --input "$cur")
  CURRENT=${#words}
  __openai_zsh_autocomplete || exit 1
done
`
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, zsh, "-f", "-c", setup+adapter+complete)
	cmd.Dir = t.TempDir()
	result, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", result)
	require.Equal(t, []string{
		"-P *@", "files", "-P *@file://", "files", "-P *@data://", "files", "-P *@file://", "files",
	}, strings.Split(strings.TrimSpace(string(result)), "\n"))
}

func TestZshJSONFileReferenceKeepsLiteralFilename(t *testing.T) {
	// Type Tab in ZLE, then finish the JSON and capture its words without
	// submitting the command. Cover both sides of the shell quote boundary.
	const inputs = `openai responses create --metadata='{"file":"@report<TAB>"}'
openai responses create --metadata='{"file":"@'report<TAB>'"}'
openai responses create --metadata="{\"file\":\"@"report<TAB>'"}'
openai responses create --metadata=$'{"file":"@report<TAB>"}'
openai responses create --metadata '{"file":"@'report<TAB>'"}'
`
	const setup = `
openai() {
  [[ "$1" == __complete ]] || return 1
  print -r -- '= copy\u0027s [1].txt'
  return 13
}
capture_buffer() {
  local -a parsed=("${(@z)BUFFER}")
  printf '%s\n' "$#parsed" "${(Q)parsed[-1]}" >>"$SUGGESTION_TEST_DIR/json-words"
  BUFFER=''
  printf '\nBUFFER_CAPTURED\n'
}
cat >"$SUGGESTION_TEST_DIR/json-inputs" <<'INPUTS'
`
	dir := runSuggestionShellPTY(t, "zsh", "", setup+strings.ReplaceAll(inputs, "<TAB>", "\t")+"INPUTS\n", false, `
set inputs [open "$env(SUGGESTION_TEST_DIR)/json-inputs" r]
while {[gets $inputs line] >= 0} {
  send -- "$line\030\007"
  expect -re {BUFFER_CAPTURED\r?\n}
}
close $inputs
send -- "exit\r"
expect eof
`)
	output, err := os.ReadFile(filepath.Join(dir, "json-words"))
	require.NoError(t, err)
	words := strings.Split(strings.TrimSuffix(string(output), "\n"), "\n")
	inputLines := strings.Split(strings.TrimSuffix(inputs, "\n"), "\n")
	require.Len(t, words, 2*len(inputLines))
	for i, input := range inputLines {
		value := words[2*i+1]
		if strings.Contains(input, "--metadata=") {
			require.Equal(t, "4", words[2*i], input)
			require.True(t, strings.HasPrefix(value, "--metadata="), input)
			value = strings.TrimPrefix(value, "--metadata=")
		} else {
			require.Equal(t, "5", words[2*i], input)
		}
		var metadata map[string]string
		require.NoError(t, json.Unmarshal([]byte(value), &metadata), input)
		require.Equal(t, "@report copy's [1].txt", metadata["file"], input)
	}
}
