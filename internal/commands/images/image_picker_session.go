package images

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

// Persistence belongs to the interactive session, never direct API commands.
func runImagePickerSession(ctx context.Context, input, output *os.File, options imagePickerOptions) (imagePickerResult, error) {
	diagnostics := imagePickerDiagnostics(ctx)
	if options.Shell == "" {
		options.Shell = os.Getenv("OPENAI_PICKER_SHELL")
	}
	if options.Shell == "" {
		// Enter launches have no hook-provided shell. Match the immediate
		// caller so the displayed command can be pasted back into that shell.
		options.Shell = cliterminal.ParentShell(ctx)
	}
	if ctx.Err() != nil || input == nil || output == nil || !term.IsTerminal(input.Fd()) || !term.IsTerminal(output.Fd()) || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return runImagePicker(ctx, input, output, options)
	}
	path, stateErr := imagePickerStatePath()
	if stateErr == nil {
		var settings imagePickerSettings
		var found bool
		settings, found, stateErr = loadImagePickerState(ctx, path)
		if stateErr == nil && found {
			options = restoreImagePickerDraft(options, settings)
		}
	}
	if err := ctx.Err(); err != nil {
		return imagePickerResult{}, err
	}
	if stateErr != nil {
		options.initialTone = imageWarning
		options.initialNote = "Could not restore the draft. Existing data is kept."
		if options.initial != nil {
			options.initialNote = "Could not read the draft. Keeping this session's choices."
		}
	}
	// Unknown, corrupt, or inaccessible state remains untouched this session.
	if stateErr != nil {
		path = ""
	}
	bindEditScope := func(result *imagePickerResult) {
		result.settings.editScope = ""
		if result.settings.editSources != "" {
			result.settings.editScope = options.editScope
		}
	}
	if generate := options.generate; generate != nil {
		options.generate = func(requestCtx context.Context, result *imagePickerResult) error {
			bindEditScope(result)
			if err := finishImagePickerSelection(requestCtx, output, diagnostics, path, result); err != nil {
				return err
			}
			return generate(requestCtx, result)
		}
	}
	result, err := runImagePicker(ctx, input, output, options)
	bindEditScope(&result)
	if err != nil || result.Canceled {
		if result.changed {
			result.draftSaved = saveImagePickerExitDraft(ctx, diagnostics, path, result.settings)
		}
		return result, err
	}
	err = finishImagePickerSelection(ctx, output, diagnostics, path, &result, options.printCommand)
	if err != nil && result.changed {
		result.draftSaved = saveImagePickerExitDraft(ctx, diagnostics, path, result.settings)
	}
	return result, err
}

func restoreImagePickerDraft(options imagePickerOptions, settings imagePickerSettings) imagePickerOptions {
	if options.initial != nil {
		return options
	}
	if settings.editSources != "" && (options.editScope == "" || settings.editScope != options.editScope) {
		options.initialNote = "This edit draft belongs to another connection. Choose attachments for this session."
		options.initialTone = imageWarning
		return options
	}
	options.initial = &settings
	if options.Prompt == "" {
		options.Prompt = settings.prompt
		// Restoring text must not turn queued Enter keys into a new request.
		options.resuming = options.resuming || settings.prompt != ""
	}
	return options
}

// Give controlled exits a short save budget, even after parent cancellation.
// Optional persistence and diagnostic failures must not change the exit status.
func saveImagePickerExitDraft(parent context.Context, diagnostics io.Writer, path string, settings imagePickerSettings) bool {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), time.Second)
	defer cancel()
	if path != "" {
		if err := saveImagePickerState(ctx, path, settings); err == nil {
			return true
		}
	}
	_, _ = fmt.Fprintln(diagnostics, "Could not save the draft.")
	return false
}

// Show the command before saving the submitted draft or starting a request.
// The retained busy form already displays it; print-only selections still echo.
// Saving now prevents a slower API response from overwriting newer selections.
func finishImagePickerSelection(ctx context.Context, output, diagnostics io.Writer, path string, result *imagePickerResult, printers ...func(string) error) error {
	result.draftSaved = false
	if err := ctx.Err(); err != nil {
		return err
	}
	if result.Canceled || len(result.Args) < 4 || (len(result.Args)-2)%2 != 0 {
		return fmt.Errorf("no image request was selected")
	}
	command := cliterminal.FormatCommand(result.Args, result.shell)
	if command == "" {
		if result.PrintOnly {
			return imageSavingFailure(imagePickerUnsupportedShell, nil)
		}
	} else if result.PrintOnly || result.workspace == nil {
		printCommand := func(text string) error { _, err := fmt.Fprintln(output, text); return err }
		if result.PrintOnly && len(printers) > 0 && printers[0] != nil {
			printCommand = printers[0]
		}
		if err := printCommand(command); err != nil {
			return imageSavingFailure("Could not print the command. No image request was started.", err)
		}
	}
	if path == "" {
		return nil
	}
	if err := saveImagePickerState(ctx, path, result.settings); err != nil {
		if canceled := ctx.Err(); canceled != nil {
			return canceled
		}
		if result.workspace != nil && !result.PrintOnly {
			result.workspace.send(imagePickerWorkspaceRows{[]string{"Could not save the draft."}})
			return nil
		}
		// Print-only exits close the workspace before saving the draft.
		// Send their warning to diagnostics, which remain available after exit.
		// Storage is optional. Do not expose stored prompts or raw filesystem
		// errors, and do not prevent an otherwise valid image request.
		if _, err := fmt.Fprintln(diagnostics, "Could not save the draft."); err != nil {
			return imageSavingFailure("Could not print the draft warning. No image request was started.", err)
		}
		return nil
	}
	result.draftSaved = true
	return nil
}
