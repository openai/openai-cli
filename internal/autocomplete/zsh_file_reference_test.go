package autocomplete

import (
	"context"
	"os/exec"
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
