package admin

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/shared/constant"
	"github.com/urfave/cli/v3"
)

type projectTierRequest func(context.Context, *cli.Command, string, *openai.AdminOrganizationProjectServiceTierSettingUpdateParams) error

// RegisterProjectServiceTiers yields to the generated resource when available.
func RegisterProjectServiceTiers(root *cli.Command, request projectTierRequest) {
	const name = "admin:organization:projects:service-tier-settings"
	if root.Command(name) != nil {
		return
	}
	projectFlag := func() cli.Flag {
		return &cli.StringFlag{Name: "project-id", Usage: "ID of the project.", Required: true, OnlyOnce: true}
	}
	run := func(ctx context.Context, cmd *cli.Command) error {
		id := cmd.String("project-id")
		if cmd.Args().Present() || !validAccessID(cmd, id) {
			return &localcommands.LocalError{Message: "Supply one project ID with --project-id and no positional arguments."}
		}
		if cmd.Name == "retrieve" {
			return request(ctx, cmd, id, nil)
		}
		update, err := projectTierUpdate(cmd)
		if err != nil {
			return err
		}
		return request(ctx, cmd, id, update)
	}
	root.Commands = append(root.Commands, &cli.Command{
		Name: name, Category: "API RESOURCE", Suggest: true, HideHelpCommand: true,
		Usage: "Inspect and update project service tiers.",
		Commands: []*cli.Command{
			{Name: "retrieve", Usage: "Show the default and enabled service tiers for a project.", HideHelpCommand: true,
				Flags: []cli.Flag{projectFlag()}, Action: run},
			{Name: "update", Usage: "Change project service tiers. Omitted settings keep their current values.", HideHelpCommand: true, DisableSliceFlagSeparator: true,
				Flags: []cli.Flag{
					projectFlag(),
					&cli.StringFlag{Name: "default", Usage: "Default tier for automatic requests (standard, fast, or scale).", OnlyOnce: true},
					&cli.StringSliceFlag{Name: "enabled-tiers", Usage: "Replace optional tiers with all or a list, or clear them with '[]' or an empty string. Supply flex, fast, or ultrafast in a JSON array or comma-separated list."},
				}, Action: run},
		},
	})
}

func projectTierUpdate(cmd *cli.Command) (*openai.AdminOrganizationProjectServiceTierSettingUpdateParams, error) {
	if !cmd.IsSet("default") && !cmd.IsSet("enabled-tiers") {
		return nil, &localcommands.LocalError{Message: "Specify --default or --enabled-tiers."}
	}
	var update openai.AdminOrganizationProjectServiceTierSettingUpdateParams
	if cmd.IsSet("default") {
		value := cmd.String("default")
		if !slices.Contains([]string{"standard", "fast", "scale"}, value) {
			return nil, &localcommands.LocalError{Message: "Use standard, fast, or scale for --default."}
		}
		update.Default = openai.AdminOrganizationProjectServiceTierSettingUpdateParamsDefault(value)
	}
	if cmd.IsSet("enabled-tiers") {
		values := cmd.StringSlice("enabled-tiers")
		if len(values) == 1 && values[0] == "all" {
			update.EnabledTiers.OfAll = constant.ValueOf[constant.All]()
			return &update, nil
		}
		tiers, err := projectOptionalTiers(values)
		if err != nil {
			return nil, err
		}
		if update.Default == "fast" && !slices.Contains(tiers, openai.ProjectOptionalServiceTierFast) {
			return nil, &localcommands.LocalError{Message: "Include fast in --enabled-tiers when setting --default fast."}
		}
		update.EnabledTiers.OfProjectOptionalServiceTierArray = tiers
	}
	return &update, nil
}

func projectOptionalTiers(values []string) ([]openai.ProjectOptionalServiceTier, error) {
	invalid := &localcommands.LocalError{Message: "Use all, '[]', or a list of flex, fast, and ultrafast for --enabled-tiers."}
	// A non-nil empty list explicitly disables all optional tiers.
	tiers := make([]openai.ProjectOptionalServiceTier, 0, len(values))
	switch {
	case len(values) == 0:
		return nil, invalid
	case len(values) == 1 && values[0] == "":
		return tiers, nil
	case len(values) == 1 && strings.HasPrefix(strings.TrimSpace(values[0]), "["):
		if err := json.Unmarshal([]byte(values[0]), &tiers); err != nil {
			return nil, invalid
		}
	default:
		for _, value := range values {
			for tier := range strings.SplitSeq(value, ",") {
				tiers = append(tiers, openai.ProjectOptionalServiceTier(tier))
			}
		}
	}
	for _, tier := range tiers {
		switch tier {
		case "flex", "fast", "ultrafast":
		default:
			return nil, invalid
		}
	}
	return tiers, nil
}
