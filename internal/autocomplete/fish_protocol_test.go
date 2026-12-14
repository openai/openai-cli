package autocomplete

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestFishFileCompletionPreservesAssignments(t *testing.T) {
	fish, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("Fish is not available")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	script, err := shellCompletions[CompletionStyleFish](&cli.Command{}, "openai")
	require.NoError(t, err)
	dir := t.TempDir()
	for _, name := range []string{
		"assets/literal%=match.png", "assets/dollar$=match.png", "assets/literal$variable=match.png", "assets/tilde~=match.png",
		"assets/brace{q}=match.png", "assets/glob*?=match.png", "assets/(sample)=match.png",
		"assets/logo.png", "assets/long name.png", "assets/a=b.png", "assets/l[bracket].png", "--file=logo.png",
		"assets/equals space=.png", "assets/colon:name.png", `assets/back\slash=.png`, "-",
	} {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0700))
		require.NoError(t, os.WriteFile(path, nil, 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(dir, "openai"), []byte("#!/bin/sh\nexec \"$OPENAI_CLI_COMPLETION_BINARY\" '-test.run=^TestShellCompletionProtocolHelper$' -- openai \"$@\"\n"), 0700))
	probe := script + `
complete -C "$OPENAI_CLI_COMPLETION_LINE"
`
	for _, tc := range []struct {
		line string
		want []string
	}{
		{`openai responses create --metadata '{"a":"@first.txt","b":"@assets/log`,
			[]string{`{"a":"@first.txt","b":"@assets/logo.png`, `{"a":"@first.txt","b":"@assets/logo.png"}`}},
		{`openai responses create --metadata '{"a":"@first.txt","b":"@assets/log"}'`, nil},
		{"openai --file assets/lo", []string{"assets/logo.png", "assets/long name.png"}},
		{"openai responses create --request-file -", []string{"-", "--file=logo.png"}},
		{"openai responses create --request-file=-", []string{"--request-file=-", "--request-file=--file=logo.png"}},
		{"openai --file=assets/lo", []string{"--file=assets/logo.png", "--file=assets/long name.png"}},
		{"openai --image=assets/lo", []string{"--image=assets/logo.png", "--image=assets/long name.png"}},
		{"openai --file=assets/a=", []string{"--file=assets/a=b.png"}},
		{"openai --file='assets/long ", []string{"--file=assets/long name.png"}},
		{"openai --file=assets/l[", []string{"--file=assets/l[bracket].png"}},
		{"openai --file --file=lo", []string{"--file=logo.png"}},
		{"openai --format=assets/lo", nil},
		{"openai --missing=assets/lo", nil},
		{"openai -- --file=assets/lo", nil},
		{"openai --file='assets/a='", []string{"--file=assets/a=b.png"}},
		{`openai --file="assets/a="`, []string{"--file=assets/a=b.png"}},
		{"openai --file='assets/colon:'", []string{"--file=assets/colon:name.png"}},
		{`openai --file='assets/literal%='`, []string{"--file=assets/literal%=match.png"}},
		{`openai --file='assets/dollar$='`, []string{"--file=assets/dollar$=match.png"}},
		{`openai --file='assets/tilde~='`, []string{"--file=assets/tilde~=match.png"}},
		{`openai --file='assets/brace{q}='`, []string{"--file=assets/brace{q}=match.png"}},
		{`openai --file='assets/glob*?='`, []string{"--file=assets/glob*?=match.png"}},
		{`openai --file='assets/(sample)='`, []string{"--file=assets/(sample)=match.png"}},
		{`openai --file="$OPENAI_CLI_COMPLETION_ASSETS/colon:"`, []string{"--file=$OPENAI_CLI_COMPLETION_ASSETS/colon:name.png"}},
		{`openai --file="$(printf assets)/colon:"`, nil},
		{"openai --file='assets/a=", []string{"--file=assets/a=b.png"}},
		{"openai --file=\"assets/a=", []string{"--file=assets/a=b.png"}},
		{`openai --file=assets/a\=`, []string{"--file=assets/a=b.png"}},
		{"openai --file='assets/equals space=", []string{"--file=assets/equals space=.png"}},
		{"openai --file=assets/colon:", []string{"--file=assets/colon:name.png"}},
		{`openai --file=assets/back\\slash=`, []string{`--file=assets/back\slash=.png`}},
		{`openai --file=$OPENAI_CLI_COMPLETION_ASSETS/lo`, []string{"--file=$OPENAI_CLI_COMPLETION_ASSETS/logo.png", "--file=$OPENAI_CLI_COMPLETION_ASSETS/long name.png"}},
		{`openai --format @'assets/literal%='`, []string{"@assets/literal%=match.png"}},
		{`openai --format @file://'assets/a='`, []string{"@file://assets/a=b.png"}},
		{`openai --format @data://"$OPENAI_CLI_COMPLETION_ASSETS/colon:"`, []string{"@data://$OPENAI_CLI_COMPLETION_ASSETS/colon:name.png"}},
		{`openai --format @file://"$(printf assets)/colon:"`, nil},
		{`openai --format '@assets/literal$variable='`, []string{"@assets/literal$variable=match.png"}},
		{`openai --format '@file://assets/literal$variable='`, []string{"@file://assets/literal$variable=match.png"}},
		{`openai --format "@data://$OPENAI_CLI_COMPLETION_ASSETS/colon:"`, []string{"@data://$OPENAI_CLI_COMPLETION_ASSETS/colon:name.png"}},
		{`openai --format 'attached @file://assets/literal$variable='`, []string{"attached @file://assets/literal$variable=match.png"}},
		{`openai --format @data://assets/lo`, []string{"@data://assets/logo.png", "@data://assets/long name.png"}},
		{"openai --format '(touch unsafe)' --file=assets/lo", []string{"--file=assets/logo.png", "--file=assets/long name.png"}},
		{"openai --format (touch unsafe) --file=assets/lo", []string{"--file=assets/logo.png", "--file=assets/long name.png"}},
	} {
		t.Run(tc.line, func(t *testing.T) {
			command := exec.Command(fish, "--no-config", "-c", probe)
			command.Dir = dir
			command.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "OPENAI_CLI_COMPLETION_HELPER=1", "OPENAI_CLI_COMPLETION_BINARY="+binary, "OPENAI_CLI_COMPLETION_LINE="+tc.line, "OPENAI_CLI_COMPLETION_ASSETS=assets")
			out, err := command.CombinedOutput()
			require.NoError(t, err, string(out))
			var got []string
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if line != "" {
					name, _, _ := strings.Cut(line, "\t")
					got = append(got, name)
				}
			}
			require.ElementsMatch(t, tc.want, got)
			_, err = os.Stat(filepath.Join(dir, "unsafe"))
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func TestFishSchemaArrayAssignment(t *testing.T) {
	if _, err := exec.LookPath("fish"); err != nil {
		t.Skip("Fish is not available")
	}
	directory := t.TempDir()
	binary, err := os.Executable()
	require.NoError(t, err)
	// Use the real completion backend and argument parser from TestMain.
	// A list from complete -C alone cannot detect an unmatched bracket on Enter.
	require.NoError(t, os.Mkdir(filepath.Join(directory, "backend"), 0700))
	require.NoError(t, os.Symlink(binary, filepath.Join(directory, "backend", "openai")))
	runPickerShellPTY(t, "fish", directory, `
set -gx PATH "$HOME/backend" $PATH
set -gx OPENAI_CLI_SCHEMA_ARGV_RECORD "$HOME/argv"
`, "openai_picker_disable", `
send -- {openai --choice=[tr}
send -- "\t\r"
expect -exact "\[true\]\r\n"
expect -exact "PICKER_TEST> "
send -- "exit\r"
expect eof
`)
	args, err := os.ReadFile(filepath.Join(directory, "argv"))
	require.NoError(t, err)
	require.JSONEq(t, `["--choice= [true]"]`, string(args))
}
