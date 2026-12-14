package autocomplete

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestSchemaValueCompletionProtocol(t *testing.T) {
	for _, style := range []CompletionStyle{CompletionStyleBash, CompletionStyleZsh, CompletionStyleFish, CompletionStylePowershell} {
		t.Run(string(style), func(t *testing.T) {
			t.Setenv("COMPLETION_STYLE", string(style))
			t.Setenv("OPENAI_CLI_COMPLETION_STATIC_VALUES", "1")
			t.Setenv("OPENAI_CLI_COMPLETION_FILE_VALUES", "1")
			t.Setenv("OPENAI_CLI_COMPLETION_PRESERVE_WORDS", "1")
			t.Setenv("OPENAI_CLI_COMPLETION_BASH_CWD", t.TempDir())
			directory := t.TempDir()
			t.Setenv("OPENAI_CLI_COMPLETION_JSON_CWD", directory)
			require.NoError(t, os.WriteFile(filepath.Join(directory, "@notes.txt"), nil, 0600))
			const email = `{"contact":"a@b.example"}`
			const key = `{"@tag":"yes"}`
			const escaped = `{"contact":"\\@@team"}`
			array := "[true]"
			stringArray := `["file"]`
			if style == CompletionStyleFish {
				array = " " + array
				stringArray = " " + stringArray
			}
			for _, tc := range []struct {
				name    string
				version string
				args    []string
				status  int
				output  string
			}{
				{"partial assigned array", "1", []string{"--list=[tr"}, 14, "--list=" + array + "\n"},
				{"assigned array menu", "1", []string{"--list=["}, 14, "--list=" + array + "\n--list=" + stringArray + "\n"},
				{"empty assignment", "1", []string{"--list="}, 14, "--list=[true]\n--list=[\"file\"]\n"},
				{"separate array", "1", []string{"--list", "[tr"}, 14, "[true]\n"},
				{"assigned array string prefix", "1", []string{`--list=["fi`}, 14, "--list=[\"file\"]\n"},
				{"closed array", "1", []string{"--list=[true]"}, 14, "--list=[true]\n"},
				{"array-shaped text", "1", []string{"--text=[tr"}, 14, "--text=[true]\n"},
				{"stale adapter array", "", []string{"--list=[tr"}, 11, ""},
				{"literal colon", "1", []string{"--choice", "a"}, 14, "a:b\n"},
				{"typed string", "1", []string{"--choice=tr"}, 14, "--choice=\"true\"\n--choice=true\n"},
				{"no match", "1", []string{"--choice", "other"}, 11, ""},
				{"stale adapter", "", []string{"--choice", "a"}, 11, ""},
				{"boolean assignment", "1", []string{"--enabled=f"}, 14, "--enabled=false\n"},
				{"boolean switch", "1", []string{"--enabled", "--cho"}, 0, "--choice\n"},
				{"curated choices", "1", []string{"--curated", "cur"}, 0, "curated\n"},
				{"curated owns unmatched prefix", "1", []string{"--curated", "a"}, 11, ""},
				{"output destination", "1", []string{"--output=-"}, 15, "--output=\n"},
				{"output filename", "1", []string{"--output=ordinary"}, 10, "--output=\n"},
				{"email", "1", []string{"--object", `{"contact":"a@`}, 14, email + "\n"},
				{"assigned email", "1", []string{`--object={"contact":"a@`}, 14, "--object=" + email + "\n"},
				{"object key", "1", []string{"--object", `{"@t`}, 14, key + "\n"},
				{"assigned object key", "1", []string{`--object={"@t`}, 14, "--object=" + key + "\n"},
				{"escaped literal", "1", []string{"--object", `{"contact":"\\@@`}, 14, escaped + "\n"},
				{"assigned escaped literal", "1", []string{`--object={"contact":"\\@@`}, 14, "--object=" + escaped + "\n"},
				{"filename starting with at", "1", []string{"--object", `{"contact":"@@notes`}, 13, "!\"}\n=.txt\n"},
				{"assigned reference", "1", []string{`--object={"contact":"@file://@notes`}, 13, "!\"}\n=.txt\n"},
				{"missing reference", "1", []string{"--object", `{"contact":"@absent`}, 13, ""},
				{"nullable list element", "1", []string{"--item", `{"content":"@file://@notes`}, 13, "!\"}\n=.txt\n"},
				{"nullable whole list", "1", []string{"--item", `[{"content":"@file://@notes`}, 13, "!\"}]\n=.txt\n"},
				{"assigned nullable whole list", "1", []string{`--tool=[{"description":"@data://@notes`}, 13, "!\"}]\n=.txt\n"},
				{"unmatched email", "1", []string{`--object={"contact":"other@`}, 13, ""},
				{"stale adapter with email", "", []string{"--object", `{"contact":"a@`}, 13, ""},
				{"stale adapter with reference", "", []string{`--object={"contact":"@@notes`}, 13, "!\"}\n=.txt\n"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					t.Setenv("OPENAI_CLI_COMPLETION_SCHEMA_VALUES", tc.version)
					domain := requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"a:b"`, `"true"`, "true"}}
					curated := &requestflag.Flag[string]{Name: "curated", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"alternative"`}}}
					var output bytes.Buffer
					root := &cli.Command{
						Name: "openai", SkipFlagParsing: true, Writer: &output,
						Flags: []cli.Flag{
							&requestflag.Flag[any]{Name: "list", BodyPath: "list", Completion: requestflag.CompletionSpec{
								Domain: requestflag.CompletionClosed, Values: []string{"[true]", `["file"]`},
							}},
							&requestflag.Flag[string]{Name: "text", Completion: requestflag.CompletionSpec{
								Domain: requestflag.CompletionClosed, Values: []string{`"[true]"`},
							}},
							&requestflag.Flag[any]{Name: "choice", Completion: domain},
							&requestflag.Flag[[]map[string]any]{Name: "item", BodyPath: "items", NullableObjectArray: true},
							&requestflag.Flag[[]map[string]any]{Name: "tool", BodyPath: "tools", NullableObjectArray: true},
							&requestflag.Flag[any]{Name: "object", BodyPath: "value", Completion: requestflag.CompletionSpec{
								Domain: requestflag.CompletionClosed,
								Values: []string{
									email, key, `{"contact":"@@team"}`,
									// These strings also match the prefix of actual nested references.
									`"{\"contact\":\"@@notes.txt\"}"`, `"{\"contact\":\"@absent.txt\"}"`,
								},
							}},
							&requestflag.Flag[bool]{Name: "enabled", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionOpen}},
							&requestflag.Flag[string]{Name: "output", Completion: requestflag.CompletionSpec{Domain: requestflag.CompletionOpen, Path: requestflag.CompletionPathFileOrStdout}},
							curated,
						},
						Commands:       []*cli.Command{{Name: "__complete", Hidden: true, SkipFlagParsing: true, Action: ExecuteShellCompletion}},
						Metadata:       map[string]any{"completion-flag-values": map[cli.Flag][]ShellCompletion{curated: {{Name: "curated"}}}},
						ExitErrHandler: func(context.Context, *cli.Command, error) {},
					}
					args := []string{"openai", "__complete"}
					if style != CompletionStyleZsh {
						args = append(args, "--")
					}
					err := root.Run(context.Background(), append(args, tc.args...))
					var status cli.ExitCoder
					require.ErrorAs(t, err, &status)
					require.Equal(t, tc.status, status.ExitCode())
					require.Equal(t, tc.output, output.String())
				})
			}
		})
	}
}

func TestBashSchemaValuesKeepLiteralArguments(t *testing.T) {
	shell, err := exec.LookPath(pickerTestShell("bash"))
	if err != nil {
		t.Skip("Bash unavailable")
	}
	directory := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(directory, "ascending"), 0700))
	adapter, err := shellCompletions[CompletionStyleBash](&cli.Command{}, "openai")
	require.NoError(t, err)
	probe := adapter + `
openai() { printf '%s\n' "$CANDIDATE"; return 14; }
COMP_LINE="$LINE"
COMP_POINT=${#COMP_LINE}
COMP_WORDS=(openai fixture "$FLAG" "$PREFIX")
COMP_CWORD=3
__openai_bash_autocomplete openai "$PREFIX" "$FLAG"
if (( ${#COMPREPLY[@]} )); then printf '%s\n' "${COMPREPLY[@]}"; fi
`
	for _, tc := range []struct{ candidate, prefix, want string }{
		{"ordinary", "or", "ordinary\n"},
		{"ascending", "as", ""},
		{"~", "", ""},
		{"~user/subdir", "", ""},
		{"n~p", "n", "n~p\n"},
	} {
		cmd := exec.Command(shell, "--noprofile", "--norc", "-c", probe)
		cmd.Dir = directory
		cmd.Env = append(os.Environ(), "CANDIDATE="+tc.candidate, "PREFIX="+tc.prefix, "FLAG=--value", "LINE=openai fixture --value "+tc.prefix)
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, string(output))
		require.Equal(t, tc.want, string(output))
	}
}

func TestBashSchemaValuesPreserveRetainedPrefix(t *testing.T) {
	shell, err := exec.LookPath(pickerTestShell("bash"))
	if err != nil {
		t.Skip("Bash unavailable")
	}
	adapter, err := shellCompletions[CompletionStyleBash](&cli.Command{}, "openai")
	require.NoError(t, err)
	probe := adapter + `
openai() { printf '%s\n' "$CANDIDATES"; return 14; }
COMP_LINE="openai fixture --choice${ASSIGNMENT:- }a:"
COMP_POINT=${#COMP_LINE}
if [[ -n "$ASSIGNMENT" ]]; then
  COMP_WORDS=(openai fixture --choice = a :)
else
  COMP_WORDS=(openai fixture --choice a :)
fi
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
__openai_bash_autocomplete openai '' a
if (( ${#COMPREPLY[@]} )); then printf '%s\n' "${COMPREPLY[@]}"; fi
`
	for _, tc := range []struct{ name, assignment, candidates, want string }{
		{"separated incompatible", "", `"a: b"`, ""},
		{"assigned incompatible", "=", `--choice="a: b"`, ""},
		{"separated mixed", "", "\"a: b\"\na:second", "second\n"},
		{"assigned mixed", "=", "--choice=a:second\n--choice=\"a: b\"", "second\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(shell, "--noprofile", "--norc", "-c", probe)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "ASSIGNMENT="+tc.assignment, "CANDIDATES="+tc.candidates)
			output, err := cmd.CombinedOutput()
			require.NoError(t, err, string(output))
			require.Equal(t, tc.want, string(output))
		})
	}
}
