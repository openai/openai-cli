package app

import (
	"context"
	"errors"
	"os"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/auth"
	"github.com/openai/openai-cli/internal/commands/codex"
	"github.com/openai/openai-cli/internal/commands/costs"
	"github.com/openai/openai-cli/internal/commands/explore"
	filecommands "github.com/openai/openai-cli/internal/commands/files"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/commands/inventory"
	"github.com/openai/openai-cli/internal/commands/manpages"
	"github.com/openai/openai-cli/internal/commands/projectconfig"
	"github.com/openai/openai-cli/internal/commands/schema"
	"github.com/openai/openai-cli/internal/commands/tokenize"
	"github.com/openai/openai-cli/internal/commands/usage"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

const configuredCommandMetadata = "openai-custom-configured"

// ConfigureCommand adds handwritten CLI behavior to the assembled command tree once.
func ConfigureCommand(root *cli.Command) {
	if root.Metadata == nil {
		root.Metadata = map[string]any{}
	}
	if configured, _ := root.Metadata[configuredCommandMetadata].(bool); configured {
		return
	}
	root.Metadata[configuredCommandMetadata] = true

	// Configure shared flags and actions before cloning the nested routes.
	adminPolicy := configureCanonicalCommands(root)
	registerNestedCommands(root, adminPolicy)
	finalizeCommandTree(root)
	configureRequestLifecycle(root)
	cli.SuggestCommand = clihelp.SuggestCommand
}

func configureCanonicalCommands(root *cli.Command) admin.Options {
	admin.RegisterOrganizationSettings(root, runOrganizationSettingsRequest)
	admin.RegisterProjectServiceTiers(root, runProjectServiceTierRequest)
	requestflag.ConfigureUnannotatedCommands(root, legacyTextUnionFields)
	root.Flags = append(root.Flags, debugCaptureFlags()...)
	configureCertificateCompatibility(root)
	configureCertificateResults(root)
	configureAudioVoices(root)
	configureVectorStoreSearch(root)
	observeSingleResponsePages(root)
	configureVectorStoreNames(root)
	requestconfig.ConfigureRootFlags(root)
	root.Flags = append(root.Flags, requestconfig.NewProfileFlag())
	auth.Register(root)
	auth.RegisterDoctor(root, GetDefaultRequestOptions)
	auth.RegisterProfiles(root)
	// Batch workflows preserve positional path inputs and need the same help annotations.
	configureBatchCommands(root)
	configureSkillFolders(root)
	clihelp.DescribeRequestInputs(root)
	configureSkillDownload(root)
	configureStoredCompletions(root)
	images.RegisterModels(root, ImageModelOptions())
	configureReadableOutput(root)
	configureResponseAnswerOutput(root)
	localcommands.ConfigureAsk(root)
	configureSkillUse(root)
	images.ConfigureResponseSaving(root, outputDiagnosticsAllowed)
	configureModelsList(root)
	images.ConfigureSaving(root, ImageSavingOptions())
	images.ConfigureCompletion(root)
	images.ConfigureShellSetup(root, writeOutputReceipt)
	configureShellSuggestions(root)
	explore.ConfigureCompletion(root)
	explore.Register(root)
	images.RegisterPreview(root, ImagePreviewOptions())
	audio.ConfigureText(root)
	configureReadableSpeech(root)
	costs.Register(root, costs.Options{
		DefaultRequestOptions: GetDefaultRequestOptions,
		PrepareRequest:        prepareAdminRead,
	})
	usageOptions := usage.Options{DefaultRequestOptions: GetDefaultRequestOptions, PrepareRequest: prepareAdminRead}
	root.Commands = append(root.Commands, usage.SummaryGroup(usageOptions))
	if group := root.Command("admin:organization:usage"); group != nil && group.Command("report") == nil {
		group.Commands = append(group.Commands, usage.ReportCommand(usageOptions))
	}
	adminPolicy := registerAdminWorkflows(root)
	admin.ConfigureProjectLifecycle(root, adminPolicy)
	webhooks.Configure(root, webhookCommandOptions())
	describeAgentsCommands(root)
	configureAgentsSessionCreation(root)
	configureDecisionsReplay(root)
	configureRequestPreviews(root)
	configureRegisteredLists(root)
	configureKeyInventory(root)
	return adminPolicy
}

func configureRequestPreviews(root *cli.Command) {
	for _, route := range []struct{ resource, action, path string }{
		{"responses", "create", "/responses"},
		{"chat:completions", "create", "/chat/completions"},
		{"responses:input-tokens", "count", "/responses/input_tokens"},
	} {
		if resource := root.Command(route.resource); resource != nil {
			if action := resource.Command(route.action); action != nil {
				requestconfig.EnableRequestFile(action)
				configureRequestPreview(action, route.path)
			}
		}
	}
}

// Shortcuts below depend on the nested resource paths created by ConfigureSubgroups.
func registerNestedCommands(root *cli.Command, adminPolicy admin.Options) {
	localcommands.ConfigureSubgroups(root)
	registerLimitsCommands(root)
	localcommands.ConfigureTasks(root)
	admin.RegisterOrganizationAudit(root, GetDefaultRequestOptions, prepareAdminRead)
	inventory.Register(root, inventory.Options{DefaultRequestOptions: GetDefaultRequestOptions})
	admin.RegisterOrgCommands(root, adminPolicy)
	projectconfig.Register(root, GetDefaultRequestOptions)
	registerAudioCommands(root)
	filecommands.Configure(root)
	configureVectorStoreWorkspace(root)
	schema.Register(root, schema.Options{
		DefaultRequestOptions: GetDefaultRequestOptions,
		Notice:                writeSchemaNotice,
		ShowReceipt:           showSchemaReceipt,
	})
	tokenize.Register(root)
	localcommands.RegisterArchiveInstall(root)
	localcommands.RegisterUpdates(root, writeOutputReceipt)
	codex.Register(root)
}

func finalizeCommandTree(root *cli.Command) {
	localcommands.RemoveFineTuningCommands(root)
	localcommands.ConfigurePresentation(root)
	manpages.Configure(root, func(command *cli.Command, message string) error {
		return ReportSaveReceipt(command, os.Stderr, message, nil)
	})
	// Include list actions added after alias creation. Decorated actions are skipped.
	configureRegisteredLists(root)
	configureDestructiveActions(root)
	configureOutputPolicy(root)
	configureCompletionValues(root)
	requestflag.AddStructuredFlags(root)
	ConfigureCommandErrors(root)
	root.Flags = append(root.Flags, requestconfig.MTLSClientFlags()...)
}

func configureRequestLifecycle(root *cli.Command) {
	previousBefore := root.Before
	root.Before = func(ctx context.Context, command *cli.Command) (context.Context, error) {
		if _, err := debugCaptureOptions(command); err != nil {
			return ctx, withParsedMissingInputCommand(command, err)
		}
		if previousBefore != nil {
			var err error
			ctx, err = previousBefore(ctx, command)
			if err != nil {
				return ctx, err
			}
		}
		if images.IsHistoryCommand(command) {
			return ctx, requestconfig.ConfigureProjectContext(ctx, command.Root())
		}
		if IsLocalUtilityCommand(command) {
			return ctx, nil
		}
		baseURL, source := command.Root().String("base-url"), "--base-url"
		if baseURL == "" {
			baseURL, source = os.Getenv("OPENAI_BASE_URL"), "OPENAI_BASE_URL"
		}
		if err := requestconfig.ValidateBaseURL(baseURL, source); err != nil {
			return ctx, err
		}
		if err := requestconfig.ConfigureProjectContext(ctx, command.Root()); err != nil {
			return ctx, err
		}
		ctx, err := requestconfig.ConfigureMTLS(ctx, command.Root())
		var missing *requestconfig.MissingMTLSOptionError
		if errors.As(err, &missing) && !command.IsSet(missing.Flag) {
			err = &clihelp.MissingInputError{
				Cause:   err,
				Message: missing.Error() + ". Add --" + missing.Flag + ".",
			}
		}
		return ctx, withParsedMissingInputCommand(command, err)
	}
}

func prepareAdminRead(command *cli.Command) ([]option.RequestOption, error) {
	return FlagOptions(command, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, true)
}
