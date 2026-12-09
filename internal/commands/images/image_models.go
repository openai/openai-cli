package images

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/imagemodels"
	"github.com/openai/openai-cli/internal/readable"
	requestconfig "github.com/openai/openai-cli/internal/request"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

const imageModelsHelp = `{{$bin := or (index .Root.Metadata "help-invocation") "openai"}}Find an image model
  {{suggest . (printf "%s images models" $bin)}}

Shows exact model names and checks metadata visibility with your key.
Checks known image models individually, without loading the full API model list.
No images are generated. Checks stop after 15 seconds, with no retries.

  --all       Include dated versions, retired models and models not visible to your key
  --account   List image models visible to your API key
  --offline   Show known names immediately, without an API key or access check

Use an exact name from the list:
  {{suggest . (printf "%s images generate --prompt \"A tiny orange robot\" --model gpt-image-2.6-flare" $bin)}}

The known list comes from this CLI's SDK; it may not include newly released models.
Visibility checks do not guarantee image-generation permissions or quota.
JSON for scripts: {{suggest . (printf "%s --format json images models" $bin)}}
Readable output also works in scripts. Failed checks keep partial results and exit nonzero.
API key setup: {{suggest . (printf "%s help setup" $bin)}}
`

// RegisterModels installs image model discovery, a CLI workflow over the existing model retrieval
// operation. Keep generated /models listing and its script contract untouched.
func RegisterModels(root *cli.Command, opts ModelOptions) {
	for _, resource := range root.Commands {
		if resource.Name == "images" {
			resource.Commands = append(resource.Commands, &cli.Command{
				Name: "models", Usage: "See exact image model names and check visibility with your key",
				Description:        "Checks known image models individually. Metadata visibility does not guarantee generation permissions. No images are generated.",
				CustomHelpTemplate: imageModelsHelp, HideHelpCommand: true, Suggest: true,
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "account", Usage: "List image models visible to your API key", HideDefault: true},
					&cli.BoolFlag{Name: "all", Usage: "Include known snapshots, retired models and models not visible to your key", HideDefault: true},
					&cli.BoolFlag{Name: "offline", Usage: "Show known names without an API request or access check", HideDefault: true},
				},
				Action: func(ctx context.Context, command *cli.Command) error { return handleImagesModels(ctx, command, opts) },
			})
			return
		}
	}
}

type imageModelsReport struct {
	Source   string               `json:"source"`
	Complete bool                 `json:"complete"`
	Models   []imagemodels.Result `json:"models"`
}

// ModelsError keeps discovery's local guidance identifiable without retaining API errors or
// rejected arguments. Only failure categories and the local help invocation
// contribute to its message.
type ModelsError struct {
	results        []imagemodels.Result
	invocation     string
	extraArguments bool
}

func (e *ModelsError) Error() string {
	return e.ReadableMessage(nil)
}

// ReadableMessage registers recovery commands only for readable output.
func (e *ModelsError) ReadableMessage(command *cli.Command, output ...io.Writer) string {
	record := func(text string) string { return clihelp.SuggestedCommand(command, output, text) }
	if e.extraArguments {
		return fmt.Sprintf("use %s to see image model names; no additional arguments are needed", record(e.invocation+" images models"))
	}
	return imageModelsFailureMessage(e.results, e.invocation, record)
}

func handleImagesModels(ctx context.Context, command *cli.Command, opts ModelOptions) error {
	invocation := imageModelsInvocation(command)
	if command.Args().Present() {
		return &ModelsError{invocation: invocation, extraArguments: true}
	}
	root := command.Root()
	human := opts.HumanOutput(command)
	report := imageModelsReport{Source: "live", Complete: true}
	var results []imagemodels.Result
	if command.Bool("offline") && command.Bool("account") {
		return fmt.Errorf("--account requires a live model list; omit --offline")
	}
	if command.Bool("offline") {
		report.Source, report.Complete = "offline", false
		for _, entry := range imagemodels.Catalog(command.Bool("all")) {
			results = append(results, imagemodels.Result{Entry: entry, Status: imagemodels.StatusNotChecked})
		}
	} else {
		// Parse request options once before parallel lookups, retaining normal
		// headers, authentication, project, endpoint and mTLS handling. Discovery
		// has no request body or stdin parameters.
		options, err := opts.RequestOptions(command, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, requestconfig.EmptyBody, true)
		if err != nil {
			return err
		}
		client := openai.NewClient(opts.DefaultRequestOptions(command)...)
		if human && !command.Bool("account") && cliterminal.IsWriterTerminal(os.Stderr) && !root.Bool("debug") && opts.DiagnosticsAllowed(ctx) {
			if _, err := fmt.Fprintln(os.Stderr, "Checking image models..."); err != nil {
				return err
			}
		}
		interruptContext, stop := signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
		checkContext, cancel := context.WithTimeout(interruptContext, 15*time.Second)
		if command.Bool("account") {
			report.Source = "account"
			results, err = imagemodels.Account(checkContext, &client.Models, options...)
		} else {
			results = imagemodels.Discover(checkContext, &client.Models, command.Bool("all"), options...)
		}
		cancel()
		if err != nil {
			return err
		}
	}
	for _, result := range results {
		report.Models = append(report.Models, result)
		if result.Status == imagemodels.StatusUnknown {
			report.Complete = false
		}
	}
	if human {
		var hints io.Writer
		if opts.DiagnosticsAllowed(ctx) {
			hints = os.Stderr
		}
		if err := writeImageModels(root.Writer, report, command.Bool("all"), invocation, hints, command); err != nil {
			return err
		}
	} else {
		// Presentation warnings use ShowJSON's stderr default, not the command error buffer.
		if err := writeImageModelsData(ctx, command, report, nil, opts); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if report.Source != "offline" && !report.Complete {
		return &ModelsError{results: results, invocation: invocation}
	}
	return nil
}

func writeImageModelsData(ctx context.Context, command *cli.Command, report imageModelsReport, stderr io.Writer, opts ModelOptions) error {
	payload, err := json.Marshal(report)
	if err != nil {
		return err
	}
	obj := gjson.ParseBytes(payload)
	// Completed checks remain presentable after discovery cancellation.
	return opts.ShowData(context.WithoutCancel(ctx), command, obj, stderr)
}

func writeImageModels(out io.Writer, report imageModelsReport, all bool, invocation string, hints io.Writer, commands ...*cli.Command) error {
	var command *cli.Command
	if len(commands) > 0 {
		command = commands[0]
	}
	if report.Source == "account" && cliterminal.IsWriterTerminal(out) {
		return writeAccountModelList(out, report.Models, all, invocation, hints, command)
	}
	presenter := clihelp.NewSuggestedText(hints, command)
	var text strings.Builder
	var guidance strings.Builder
	if report.Source == "offline" {
		text.WriteString("Known image models — access not checked (offline)\n\n")
	} else {
		text.WriteString("Image models — checked with your API key\n\n")
	}
	table := tabwriter.NewWriter(&text, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "MODEL\tSTATUS")
	hidden, shown := 0, 0
	choice := ""
	for _, model := range report.Models {
		if !all && (model.Status == imagemodels.StatusNotVisible || model.Status == imagemodels.StatusRetired) {
			hidden++
			continue
		}
		fmt.Fprintf(table, "%s\t%s\n", model.ID, imageModelStatusText(model))
		shown++
		if model.Status == imagemodels.StatusVisible || model.Status == imagemodels.StatusNotChecked {
			if choice == "" {
				choice = model.ID
			}
		}
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if shown == 0 {
		text.WriteString("No known, active image models were visible to this key.\n")
	}
	if hidden > 0 {
		fmt.Fprintf(&text, "\n%d retired or not visible.\n", hidden)
		fmt.Fprintf(&guidance, "Include them and dated versions: %s\n", clihelp.SuggestedCommand(command, []io.Writer{presenter}, invocation+" images models --all"))
	}
	if choice != "" {
		fmt.Fprintf(&guidance, "Choose a model:\n  %s\n", clihelp.SuggestedCommand(command, []io.Writer{presenter}, fmt.Sprintf("%s images generate --prompt \"A tiny orange robot\" --model %s", invocation, choice)))
	}

	if report.Source == "account" {
		text.WriteString("\nModel metadata identifies known image families. Capabilities of other IDs are unknown.\n")
	} else {
		text.WriteString("\nKnown image IDs from this CLI; newly released models may not be listed.\n")
	}
	if report.Source != "offline" {
		text.WriteString("Visible means model information was accessible; generation permissions can differ.\n")
	}
	if err := readable.WriteText(out, text.String()); err != nil {
		return err
	}
	if hints != nil && guidance.Len() > 0 {
		return presenter.WriteText(guidance.String())
	}
	return nil
}

// The API already filtered this list by key. Show a status only when it adds information.
func writeAccountModelList(out io.Writer, models []imagemodels.Result, all bool, invocation string, hints io.Writer, command *cli.Command) error {
	var rows strings.Builder
	var choice string
	catalog := imagemodels.Catalog(true)
	best := len(catalog)
	hidden := 0
	for _, model := range models {
		if !all && model.Status == imagemodels.StatusRetired {
			hidden++
			continue
		}
		fmt.Fprintf(&rows, "  %s", model.ID)
		if model.Status != imagemodels.StatusVisible {
			fmt.Fprintf(&rows, "  %s", imageModelStatusText(model))
		} else {
			rank := slices.IndexFunc(catalog, func(entry imagemodels.Entry) bool { return entry.ID == model.ID })
			if model.ShutdownDate != "" {
				fmt.Fprintf(&rows, "  retires %s", model.ShutdownDate)
			}
			if rank < 0 {
				rows.WriteString("  capabilities unverified")
			} else if rank < best {
				choice = model.ID
				best = rank
			}
		}
		rows.WriteByte('\n')
	}
	var result string
	if rows.Len() > 0 {
		result = "Image models for this API key\n" + rows.String()
	} else {
		result = "No active image models listed for this API key.\n"
	}
	if hidden > 0 {
		result += fmt.Sprintf("\nRetired models hidden: %d. Use --all to include them.\n", hidden)
	}
	if err := readable.WriteText(out, result); err != nil || hints == nil {
		return err
	}
	presenter := clihelp.NewSuggestedText(hints, command)
	var label, example string
	switch {
	case choice != "":
		if command != nil {
			for _, flag := range []string{"base-url", "header", "api-key", "admin-api-key", "organization", "project", "profile", requestconfig.MTLSClientCertFileFlag, requestconfig.MTLSClientKeyFileFlag} {
				if imageConnectionOverride(command.Root(), flag) {
					return presenter.WriteText("\nTo generate an image, use this model with the same connection options.\n")
				}
			}
		}
		label = "Try this model"
		example = invocation + " images generate --model " + choice + " --prompt \"A blue teapot\""
	case len(models) == 0:
		label = "Browse known models"
		example = invocation + " images models --offline"
	default:
		return nil
	}
	return presenter.WriteText("\n" + label + "\n  " + clihelp.SuggestedCommand(command, []io.Writer{presenter}, example) + "\n")
}

func imageModelStatusText(model imagemodels.Result) string {
	switch model.Status {
	case imagemodels.StatusVisible:
		if model.ShutdownDate != "" {
			return "Visible (retires " + model.ShutdownDate + ")"
		}
		return "Visible"
	case imagemodels.StatusNotVisible:
		return "Not visible to this key"
	case imagemodels.StatusRetired:
		return "Retired " + model.ShutdownDate
	case imagemodels.StatusNotChecked:
		return "Not checked"
	default:
		switch model.Failure {
		case imagemodels.FailureAuthentication:
			return "Could not check (authentication)"
		case imagemodels.FailureForbidden:
			return "Could not check (access denied)"
		case imagemodels.FailureRateLimit:
			return "Could not check (rate limit)"
		case imagemodels.FailureTimeout:
			return "Could not check (timeout)"
		default:
			return "Could not check"
		}
	}
}

func imageModelsFailureMessage(results []imagemodels.Result, invocation string, recorders ...func(string) string) string {
	record := func(text string) string { return text }
	if len(recorders) > 0 {
		record = recorders[0]
	}
	failures := make(map[imagemodels.Failure]bool)
	for _, result := range results {
		if result.Status == imagemodels.StatusUnknown {
			failures[result.Failure] = true
		}
	}
	message := "Some model checks could not be completed. Unchecked models have not been verified."
	switch {
	case failures[imagemodels.FailureAuthentication]:
		message = "The API did not accept authentication for a model check. Check your key or endpoint credentials.\nAPI key setup: " + record(invocation+" help setup")
	case failures[imagemodels.FailureRateLimit]:
		message = "The API rate-limited model checks. Wait briefly before trying again."
	case failures[imagemodels.FailureTimeout] || failures[imagemodels.FailureServer]:
		message = "Some model checks timed out or the API could not complete them. Try again shortly."
	case failures[imagemodels.FailureForbidden]:
		message = "The API denied access to one or more model checks. Check your key's permissions."
	case failures[imagemodels.FailureNetwork]:
		message = "Could not reach the API for every model check. Check your connection and try again."
	case failures[imagemodels.FailureInvalidResponse]:
		message = "The API returned an unexpected model response. Those models have not been verified."
	}
	return message + "\nBrowse known names without an API check: " + record(invocation+" images models --offline")
}

// Use the help system's already quoted executable name for runnable examples.
func imageModelsInvocation(command *cli.Command) string {
	invocation, _ := command.Root().Metadata["help-invocation"].(string)
	if invocation == "" {
		return "openai"
	}
	return invocation
}
