package images

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/openai/openai-cli/internal/imageprefs"
	"github.com/urfave/cli/v3"
)

func imageInlinePreferencePath() (string, error) {
	directory, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, "openai", "image-preferences.json"), nil
}

// Keep recovery paths useful without exposing resolved configuration values.
func imageInlinePreferenceLocation(goos string) string {
	switch goos {
	case "darwin":
		return "$HOME/Library/Application Support/openai/image-preferences.json"
	case "windows":
		return `%AppData%\openai\image-preferences.json`
	default:
		return "$XDG_CONFIG_HOME/openai/image-preferences.json, or $HOME/.config/openai/image-preferences.json when XDG_CONFIG_HOME is unset"
	}
}

// An explicit flag, including auto, bypasses preferences. Pipes never need to
// read this terminal-only preference and cannot activate a font.
func imageInlineMode(ctx context.Context, command *cli.Command, terminal bool) (string, error) {
	mode := command.String("inline")
	if mode != "auto" && mode != "on" && mode != "off" {
		return "", imageSavingFailure("--inline must be auto, on or off.", nil)
	}
	if command.IsSet("inline") || !terminal {
		return mode, nil
	}
	return storedImageInlineMode(ctx)
}

func storedImageInlineMode(ctx context.Context) (string, error) {
	path, err := imageInlinePreferencePath()
	if err != nil {
		return "off", err
	}
	return imageprefs.Load(ctx, path)
}

func imageInlinePreferenceCommands(receipt func(context.Context, string) error, suggestedReceipts ...func(context.Context, *cli.Command, string, []string) error) []*cli.Command {
	var commands []*cli.Command
	for _, mode := range []string{"on", "off"} {
		commands = append(commands, &cli.Command{
			Name: mode, Usage: "Remember automatic image previews " + mode + ".",
			Description: "Applies to future image generation, edits and variations on this computer. No API request or key is needed.\nPer-command --inline auto, on or off overrides it. Explicit images preview ignores this preference.\nTurning on also allows image-font activation in a local Apple Terminal tab.",
			Action: func(ctx context.Context, command *cli.Command) error {
				if command.Args().Len() != 0 {
					return imageSavingFailure("This command takes no arguments. Use openai images inline on or openai images inline off.", nil, "openai images inline on", "openai images inline off")
				}
				if err := validateLocalImageOutput(command); err != nil {
					return err
				}
				path, err := imageInlinePreferencePath()
				if err != nil {
					return imageSavingFailure("Could not find your configuration folder. Check the environment settings for "+imageInlinePreferenceLocation(runtime.GOOS)+".", err)
				}
				if err := imageprefs.Save(ctx, path, mode == "on"); err != nil {
					return imageSavingFailure("Could not save the inline preference. Existing settings were kept. Check permissions and settings in "+imageInlinePreferenceLocation(runtime.GOOS)+". Move an invalid settings file aside before trying again.", err)
				}
				message := "Automatic image previews " + mode + ".\nOverride once: --inline auto|on|off\nImage preview help: openai images preview --help"
				if mode == "on" {
					message += "\nOn also permits image-font activation in local Apple Terminal."
				}
				if len(suggestedReceipts) > 0 && suggestedReceipts[0] != nil {
					return suggestedReceipts[0](ctx, command, message, []string{"openai images preview --help"})
				}
				return receipt(ctx, message)
			},
		})
	}
	return commands
}

func validateLocalImageOutput(command *cli.Command) error {
	root := command.Root()
	if format := strings.ToLower(root.String("format")); format != "" && format != "auto" && format != "text" {
		return imageSavingFailure("This local image command uses readable output; use --format auto or text.", nil)
	}
	if root.String("transform") != "" || root.Bool("raw-output") {
		return imageSavingFailure("This local image command cannot use --transform or --raw-output.", nil)
	}
	return nil
}

func imageCommandWriter(command *cli.Command) io.Writer {
	if out := command.Root().Writer; out != nil {
		return out
	}
	return os.Stdout
}
