package explore_test

import (
	"testing"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/commands/explore"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestGuideFieldsFromInstalledCommands(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)

	_, required, choices := explore.GuideFieldsForTest(root, root.Command("files").Command("upload"))
	require.ElementsMatch(t, []string{"file", "purpose"}, required)
	require.Contains(t, choices["purpose"], "batch")
	require.NotContains(t, choices["purpose"], "assistants_output")

	_, required, _ = explore.GuideFieldsForTest(root, root.Command("batches").Command("create"))
	require.ElementsMatch(t, []string{"completion-window", "endpoint", "input-file-id"}, required)

	names, _, choices := explore.GuideFieldsForTest(root, root.Command("responses").Command("create"))
	require.Contains(t, names, "input")
	require.NotEmpty(t, choices["model"])

	_, required, _ = explore.GuideFieldsForTest(root, root.Command("files").Command("get"))
	require.Contains(t, required, "file-id")

	var commandsWithInputs, requiredInputs int
	var visit func(*cli.Command, string)
	visit = func(command *cli.Command, path string) {
		if command.Metadata["help-command-section"] == "Retired commands" || command.Name == "explore" {
			return
		}
		for _, child := range command.VisibleCommands() {
			visit(child, path+" "+child.Name)
		}
		if command.Action == nil || len(command.VisibleCommands()) != 0 || command.SkipFlagParsing {
			return
		}
		names, required, _ := explore.GuideFieldsForTest(root, command)
		if len(names) != 0 {
			commandsWithInputs++
		}
		for _, flag := range command.VisibleFlags() {
			if req, ok := flag.(requestflag.RequiredFlagOrStdin); ok && req.IsRequiredAsFlagOrStdin() {
				require.Contains(t, required, flag.Names()[0], path)
				requiredInputs++
			}
		}
	}
	visit(root, root.Name)
	require.Positive(t, requiredInputs)
	t.Logf("%d commands with guided fields, %d required request inputs", commandsWithInputs, requiredInputs)
}

func TestGuideReviewUsesInstalledInputContracts(t *testing.T) {
	root := commands.Command
	app.ConfigureCommand(root)
	_, _, err := app.ConfigureHelp(root, []string{"openai", "explore"})
	require.NoError(t, err)
	for _, tc := range []struct {
		path          []string
		values        map[string]string
		want, warning string
	}{
		{[]string{"ask"}, nil, "", "PROMPT"},
		{[]string{"ask"}, map[string]string{"PROMPT": "hello world"}, "ask 'hello world'", ""},
		{[]string{"audio", "export"}, map[string]string{"output": "out.wav"}, "", "ID"},
		{[]string{"batches", "submit"}, nil, "", "--file"},
		{[]string{"embeddings", "create"}, map[string]string{"model": "example", "input-structured": "[1,2]"}, "--input-structured '[1,2]'", ""},
		{[]string{"moderations", "create"}, map[string]string{"input": "literal", "input-structured": "[1]"}, "", "either"},
		{[]string{"chat", "completions", "create"}, map[string]string{"request-file": "absent.json"}, "--request-file absent.json", ""},
		{[]string{"files", "create"}, nil, "", "unsupported route"},
	} {
		preview, notice := explore.GuidePreviewForTest(root, tc.path, tc.values)
		if tc.warning != "" {
			require.Empty(t, preview, tc.path)
			require.Contains(t, notice, tc.warning, tc.path)
		} else {
			require.Empty(t, notice, tc.path)
			require.Contains(t, preview, tc.want, tc.path)
		}
	}
}
