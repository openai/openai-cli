package app

import (
	"context"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands/skills"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

// Reuse Responses parsing, streaming, output and error handling. The shortcut
// owns tool configuration and exposes only the controls needed for one task.
func configureSkillUse(root *cli.Command) {
	group, responses := root.Command("skills"), root.Command("responses")
	if group == nil || responses == nil || group.Command("use") != nil {
		return
	}
	create := responses.Command("create")
	if create == nil || create.Action == nil {
		return
	}
	use := &cli.Command{
		Name: "use", Usage: "Use a skill with Hosted Shell to complete a task.",
		HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "skill-id", OnlyOnce: true, Usage: "ID of the uploaded skill."},
			&cli.StringFlag{Name: "version", OnlyOnce: true, Usage: "Version number or latest. Omit to use the default."},
		},
		Metadata: map[string]any{"help-content": clihelp.Content{
			InputNote: "Run openai skills use to pick a skill and version in the terminal. Scripts can pass --skill-id and --input. Add --version to override the default. The CLI asks the model to read SKILL.md before answering. Model and Hosted Shell charges may apply.",
		}},
	}
	for _, flag := range create.Flags {
		switch flag.Names()[0] {
		case "input", "model", "stream", "answer-only", "store", "max-output-tokens":
			use.Flags = append(use.Flags, flag)
		}
	}
	setBriefFlagDescriptions(use, map[string]string{
		"input":             "Task text, @file or @- for stdin.",
		"model":             "Model ID for the task.",
		"stream":            "Stream the response as it is generated.",
		"max-output-tokens": "Output token limit, including reasoning tokens.",
	})
	use.Action = skills.Use(create.Action, func(ctx context.Context, command *cli.Command) (skills.Selection, error) {
		// Do not consume the task or stdin while listing the project's skills.
		opts, err := FlagOptions(command.Root(), apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, true)
		if err != nil {
			return skills.Selection{}, err
		}
		client := openai.NewClient(GetDefaultRequestOptions(command)...)
		return skills.Choose(ctx, &client, opts)
	})
	group.Commands = append(group.Commands, use)
}
