// Package app owns the CLI invocation lifecycle.
package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"

	"github.com/openai/openai-cli/internal/clihelp"
	batchcommands "github.com/openai/openai-cli/internal/commands/batches"
	"github.com/openai/openai-cli/internal/commands/schema"
	"github.com/openai/openai-cli/internal/commandsuggest"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/openai/openai-cli/internal/updatenotice"
	"github.com/urfave/cli/v3"
)

// Run executes one CLI process invocation and returns its exit status.
// The caller supplies the process-scoped command tree; Run is called once per process.
func Run(ctx context.Context, argv []string, app *cli.Command) int {
	if updatenotice.RunUpdateHelper(argv) {
		return 0
	}
	if handled, err := terminalimage.RunKittyOutputHelper(argv); handled {
		if err != nil {
			fmt.Fprintln(os.Stderr, "Image output helper failed.")
			return 1
		}
		return 0
	}
	if handled, err := batchcommands.RunBatchOutputHelper(argv); handled {
		if err != nil {
			return 1
		}
		return 0
	}
	if handled, err := batchcommands.RunBatchDirectoryHelper(argv); handled {
		if err != nil {
			return 1
		}
		return 0
	}
	ConfigureCommand(app)
	inputModeError := requestflag.ConfigureInputMode(app, os.Getenv(requestflag.InputModeEnv))
	if inputModeError != nil {
		app.Before = func(ctx context.Context, _ *cli.Command) (context.Context, error) { return ctx, inputModeError }
	}
	finishSuggestions := commandsuggest.Configure(app)
	defer finishSuggestions()
	app.Flags = append(app.Flags, requestconfig.NewRequestHeaderFlag())

	completing := len(argv) > 1 && argv[1] == "__complete"
	if completing {
		prepareForAutocomplete(app)
	}

	args, showingHelp, err := ConfigureHelp(app, argv)
	ConfigureCommandErrors(app)

	if err == nil {
		if allowFirstRunSetup(argv, showingHelp) {
			SetupImagePickerShellOnFirstRun(ctx, argv, app)
		}
		err = RunWithOutputPolicy(ctx, app, func(ctx context.Context) error {
			return clihelp.RunWithPager(ctx, app, argv, func() error {
				return runWithRequestConfiguration(ctx, app, args, completing)
			})
		})
	}
	if err != nil {
		err = sanitizeAdminKeyCreateError(app, err)
		prepareDoctorDiagnostic(app, args, err)
		exitCode := 1

		// Preserve custom exit codes through command-context wrappers.
		var exitErr cli.ExitCoder
		if errors.As(err, &exitErr) {
			exitCode = exitErr.ExitCode()
		}
		if schemaSelected(app) {
			showSchemaFailure(app, err)
		} else if showErr := ShowCommandError(app, err, os.Stderr); showErr != nil {
			_ = ShowCommandErrorFallback(err, showErr, os.Stderr)
		}
		return exitCode
	}
	showUpdateNotice(ctx, argv, app, updatenotice.CheckOrUpdate)
	return 0
}

// Preserve ordinary interactive help setup. A switch consumed as an option
// value must not start a filesystem operation before the dispatch guard runs.
func allowFirstRunSetup(argv []string, showingHelp bool) bool {
	if len(argv) < 2 {
		return true
	}
	switches := countRequestSwitches(argv[1:])
	return switches.preview == 0 && (switches.help == 0 || showingHelp)
}

func prepareForAutocomplete(cmd *cli.Command) {
	// urfave/cli does not handle flag completions and will print an error if we inspect a command with invalid flags.
	// This skips that sort of validation
	cmd.SkipFlagParsing = true
	for _, child := range cmd.Commands {
		prepareForAutocomplete(child)
	}
}

// runWithRequestConfiguration confines SDK environment normalization to one CLI invocation.
// Helper and pager children inherit the effective URL; the parent shell is unchanged.
func runWithRequestConfiguration(ctx context.Context, app *cli.Command, args []string, completing bool) (err error) {
	baseURL, baseURLSet := os.LookupEnv("OPENAI_BASE_URL")
	restoreBaseURL := false
	requestSetup := app.Before
	app.Before = func(ctx context.Context, command *cli.Command) (context.Context, error) {
		// Inspect parsed command selection, never arbitrary flag values.
		if completing || command.Args().First() == "help" {
			return ctx, nil
		}
		// Public completion setup can edit shell profiles. It must check for
		// consumed switches even though it skips API configuration.
		completion := command.Args().First() == "@completion"
		localUtility := completion || IsLocalUtilityCommand(command)
		doctor := app.Command("doctor")
		onlineDoctor := doctor != nil && app.Command(app.Args().First()) == doctor && doctor.Bool("online")
		if explicitURL := command.Root().String("base-url"); (!localUtility || onlineDoctor) && explicitURL != "" {
			// The SDK parses environment defaults before applying explicit options.
			if _, parseErr := url.Parse(baseURL); baseURLSet && parseErr != nil {
				if err := os.Setenv("OPENAI_BASE_URL", explicitURL); err != nil {
					return ctx, err
				}
				restoreBaseURL = true
			}
		} else if !localUtility && baseURLSet {
			if err := requestconfig.ValidateBaseURL(baseURL, "OPENAI_BASE_URL"); err != nil {
				return ctx, err
			}
		}
		if len(args) > 1 {
			if err := checkRequestSwitches(command, countRequestSwitches(args[1:])); err != nil {
				return ctx, err
			}
		}
		if !completion && requestSetup != nil {
			return requestSetup(ctx, command)
		}
		return ctx, nil
	}
	defer func() {
		app.Before = requestSetup
		if restoreBaseURL {
			if restoreErr := os.Setenv("OPENAI_BASE_URL", baseURL); restoreErr != nil {
				err = errors.Join(err, restoreErr)
			}
		}
	}()
	ctx = schema.WithHelpOrVersionIntent(ctx, args)
	return app.Run(ctx, args)
}
