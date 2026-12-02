package app

import (
	"context"
	"net/http"
	"os"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v3"
	"github.com/urfave/cli/v3"
)

func configureSkillDownload(root *cli.Command) {
	skills, content := root.Command("skills"), root.Command("skills:content")
	if skills == nil || content == nil || skills.Command("download") != nil {
		return
	}
	retrieve := content.Command("retrieve")
	if retrieve == nil {
		return
	}
	download := commands.CloneResourceCommand(retrieve)
	download.Name, download.Aliases = "download", nil
	download.Usage = "Download a skill ZIP using its default version or a specific version."
	download.Flags = append(download.Flags, &requestflag.Flag[string]{
		Name: "version", PathParam: "version", InputPolicy: requestflag.InputPolicyText,
		Usage: "Download this version instead of the default.",
	})
	download.Metadata["help-content"] = clihelp.Content{
		InputNote: "Supply the skill ID as an argument or with --skill-id. Piped JSON/YAML accepts skill_id and an optional version.",
		Examples:  []clihelp.Example{{Command: "skills download skill_example --version 2 -o skill.zip"}},
	}
	download.Action = downloadSkill
	skills.Commands = append(skills.Commands, download)
}

func downloadSkill(ctx context.Context, cmd *cli.Command) error {
	args := cmd.Args()
	if args.Len() > 1 || (args.Present() && cmd.IsSet("skill-id")) {
		return &commands.LocalError{Message: "Supply one skill ID. Use --version to select a version."}
	}
	if args.Present() {
		if err := cmd.Set("skill-id", args.First()); err != nil {
			return err
		}
	}
	// Resolve flags and piped input together before selecting the endpoint.
	opts, err := FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, false)
	if err != nil {
		return err
	}
	client := openai.NewClient(GetDefaultRequestOptions(cmd)...)
	skillID := cmd.String("skill-id")
	var response *http.Response
	if cmd.IsSet("version") {
		response, err = client.Skills.Versions.Content.Get(ctx, skillID, cmd.String("version"), opts...)
	} else {
		response, err = client.Skills.Content.Get(ctx, skillID, opts...)
	}
	if err != nil {
		return err
	}
	receipt, err := WriteBinaryResponse(response, os.Stdout, cmd.String("output"))
	return ReportSaveReceipt(cmd, os.Stderr, receipt, err)
}
