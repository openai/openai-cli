package admin

import (
	"context"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

type removalPreviewCount struct{}

// WithRemovalPreviewIntent counts preview flags before parsing. A missing value
// can consume --dry-run, even when a later flag replaces that value.
func WithRemovalPreviewIntent(ctx context.Context, argv []string) context.Context {
	count := 0
	for i, arg := range argv {
		if i == 0 || !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, _ := strings.Cut(arg, "=")
		if name == "--dry-run" || name == "-dry-run" {
			count++
		}
	}
	if count == 0 {
		return ctx
	}
	return context.WithValue(ctx, removalPreviewCount{}, count)
}

// Install the preview before alias creation. Ordinary writes still use the
// generated action and the shared destructive confirmation middleware.
func configureRemovalPreview(cmd *cli.Command, policy Options, help clihelp.Content) {
	if cmd == nil || cmd.Action == nil {
		return
	}
	if cmd.Metadata == nil {
		cmd.Metadata = map[string]any{}
	}
	cmd.Metadata["help-content"] = help
	cmd.CustomHelpTemplate = ""
	cmd.Flags = append(cmd.Flags, orgDryRunFlag())
	apply := cmd.Action
	cmd.Action = func(ctx context.Context, cmd *cli.Command) error {
		if count, _ := ctx.Value(removalPreviewCount{}).(int); count > cmd.Count("dry-run") {
			return &SetupError{message: "The CLI could not parse --dry-run. Check for a missing flag value.", code: 3}
		}
		if !cmd.Bool("dry-run") {
			return apply(ctx, cmd)
		}
		return previewProjectRemoval(cmd, policy)
	}
}

func previewProjectRemoval(cmd *cli.Command, policy Options) error {
	// Match the generated actions. Explicit flags win, then positional IDs,
	// then any missing path fields from piped JSON or YAML.
	names := []string{"project-id"}
	if cmd.Name == "delete" {
		names = append(names, "user-id")
	}
	args := cmd.Args().Slice()
	for _, name := range names {
		if !cmd.IsSet(name) && len(args) > 0 {
			if err := cmd.Set(name, args[0]); err != nil {
				return &SetupError{message: "Check --" + name + ".", code: 3}
			}
			args = args[1:]
		}
	}
	if len(args) != 0 {
		return &SetupError{message: "Supply each ID only once, as a flag or a positional argument.", code: 3}
	}
	_, err := requestconfig.FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets,
		requestconfig.EmptyBody, false, os.Stdin, requestconfig.PreparationHooks{})
	if err != nil {
		return err
	}
	for _, name := range names {
		// The shared path parser converts a piped null to the string "null".
		if id := cmd.String(name); id == "null" || !auditResourceID(id) {
			return &SetupError{message: "Check --" + name + ". Use an exact ID.", code: 3}
		}
	}
	plan := orgActionPlan{Action: "archive", Project: cmd.String("project-id")}
	if cmd.Name == "delete" {
		plan.Action = "remove_member"
		plan.UserID = cmd.String("user-id")
	}
	return plan.present(cmd, policy)
}
