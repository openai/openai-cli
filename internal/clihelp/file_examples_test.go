package clihelp

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestFilesHelpPreservesDefaultAndSuppliedExamples(t *testing.T) {
	for _, path := range []string{"files create", "files upload"} {
		for _, width := range []int{40, 80} {
			t.Run(fmt.Sprintf("%s/%d", path, width), func(t *testing.T) {
				command := &cli.Command{Name: strings.TrimPrefix(path, "files "), Usage: "Upload a file."}
				fallback := strings.Join(strings.Fields(commandHelpAtWidth(command, "openai", path, width)), " ")
				if !strings.Contains(fallback, "--file ./example.txt") || !strings.Contains(fallback, "example.txt is the path") {
					t.Fatalf("default example or explanation disappeared: %s", fallback)
				}
				command.Metadata = map[string]any{"help-content": Content{Examples: []Example{
					{Description: "Upload an existing file:", Command: `files upload "upload space.txt" --purpose user_data`},
				}}}
				owned := commandHelpAtWidth(command, "openai", path, width)
				if !strings.Contains(owned, `openai files upload "upload space.txt" --purpose user_data`) {
					t.Fatalf("supplied executable example disappeared: %s", owned)
				}
				if strings.Contains(owned, "example.txt") {
					t.Fatalf("default explanation leaked into supplied content: %s", owned)
				}
			})
		}
	}
}

func TestFilesPermissionNotesAtNarrowWidths(t *testing.T) {
	for _, name := range []string{"create", "upload"} {
		for _, supplied := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/supplied=%t", name, supplied), func(t *testing.T) {
				command := &cli.Command{Name: name, Usage: "Upload a file."}
				example := "files " + name + " --file ./example.txt --purpose assistants"
				if supplied {
					example = `files upload "upload space.txt" --purpose user_data`
					command.Metadata = map[string]any{"help-content": Content{
						Notes:    "Existing note.",
						Examples: []Example{{Command: example}},
					}}
				}
				files := &cli.Command{Name: "files", Commands: []*cli.Command{command}}
				root := &cli.Command{Name: "openai", Commands: []*cli.Command{files}, Writer: io.Discard}
				// Run establishes the parent links required for compact help.
				args, _, err := Configure(root, []string{"openai", "files", name, "--help"})
				require.NoError(t, err)
				require.NoError(t, root.Run(t.Context(), args))
				for _, width := range []int{40, 80} {
					got := commandHelpAtWidth(command, "openai", "files "+name, width)
					require.Contains(t, got, "\nEXAMPLE\n  $ openai "+example+"\n")
					require.NotContains(t, got, "\nNOTES\n")
					if supplied {
						require.Contains(t, got, "  Existing note.\n")
					}
					checkFilesPermissionLines(t, got, width)
				}
				root.Metadata["help-all"] = true
				full := commandHelpAtWidth(command, "openai", "files "+name, 40)
				require.Contains(t, full, "\nNOTES\n")
				require.Contains(t, full, "  Key setup: openai help setup\n")
				if supplied {
					require.Contains(t, full, "  Existing note.\n")
				}
				checkFilesPermissionLines(t, full, 40)
			})
		}
	}
}

func checkFilesPermissionLines(t *testing.T, help string, width int) {
	t.Helper()
	require.Equal(t, 1, strings.Count(help, "For restricted keys"), help)
	// Only prose wraps. The command example must remain copyable on one line.
	start := strings.Index(help, "\n  For restricted keys")
	require.GreaterOrEqual(t, start, 0, help)
	note, _, _ := strings.Cut(help[start+1:], "\n\n")
	note, _, _ = strings.Cut(note, "\n  Key setup:")
	for line := range strings.SplitSeq(strings.TrimSuffix(note, "\n"), "\n") {
		require.Equal(t, "  "+strings.TrimSpace(line), line)
		require.LessOrEqual(t, ansi.StringWidth(line), width, "line %q", line)
	}
	require.Contains(t, strings.Join(strings.Fields(note), " "),
		"both the key and your project role. Uploads require Files Write. Batch Write includes Files Write.")
}

func TestSearchResultsPreserveFilesUploadOrder(t *testing.T) {
	command := &cli.Command{Name: "explore", Writer: io.Discard}
	upload := commandsuggest.Candidate{Command: "openai files upload", Description: "Upload a local file."}
	batch := commandsuggest.Candidate{
		Command:     `openai files upload "batch requests.jsonl" --purpose batch`,
		Description: "Upload a Batch input file.",
	}

	// Compare complete entries because the bare command is a prefix of the example.
	for _, matches := range [][]commandsuggest.Candidate{{upload, batch}, {batch, upload}} {
		want := fmt.Sprintf("MATCHING COMMANDS\n  %s\n    %s\n\n  %s\n    %s\n",
			matches[0].Command, matches[0].Description, matches[1].Command, matches[1].Description)
		require.Equal(t, want, SearchResults(command, matches))
	}
}

func TestSearchCommandTextIncludesFilesPermissions(t *testing.T) {
	for _, tc := range []struct{ path, note string }{
		{"files", "Uploads require Files Write."},
		{"files create", "Uploads require Files Write."},
		{"files list", "You need Files Read."},
		{"files delete", "allow file deletion."},
	} {
		t.Run(tc.path, func(t *testing.T) {
			command := &cli.Command{Usage: "Original usage.", Description: "Original description."}
			for _, supplied := range []bool{false, true} {
				if supplied {
					command.Metadata = map[string]any{"help-content": Content{
						Description: command.Description,
						Examples:    []Example{{Command: "example-only"}},
					}}
				}
				summary, detail := SearchCommandText(command, tc.path)
				require.Equal(t, command.Usage, summary)
				require.Contains(t, detail, command.Description)
				require.Equal(t, 1, strings.Count(detail, tc.note), detail)
				require.NotContains(t, detail, "example-only")
			}
		})
	}
	command := &cli.Command{Usage: "Other usage.", Description: "Other description."}
	_, detail := SearchCommandText(command, "responses create")
	require.Equal(t, command.Description, detail)
}
