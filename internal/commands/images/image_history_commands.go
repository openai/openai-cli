package images

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/clihelp"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/request"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

const imageHistoryLocal = "openai-images-history-local"

func IsHistoryCommand(command *cli.Command) bool {
	root := command.Root()
	group := root.Command(root.Args().First())
	if group == nil || group.Name != "images" {
		return false
	}
	local := group.Command(group.Args().First())
	return local != nil && local.Metadata[imageHistoryLocal] == true
}
func imageHistoryCommand() *cli.Command {
	cmd := &cli.Command{Name: "history", Usage: "Browse private saved image records from the past 30 days.", Description: "List saved generations and edits. History uses the current endpoint and project. Each result points to its original file. Set OPENAI_IMAGE_HISTORY=off to skip recording future saves.", Metadata: map[string]any{imageHistoryLocal: true}, Flags: imageHistoryListFlags(), Action: runImageHistory}
	for _, spec := range []struct{ name, usage, args string }{
		{"list", "List saved generations and edits.", ""},
		{"show", "Show settings, usage, paths, checksums, and revised prompts.", "ID|latest"},
		{"recipe", "Export request settings as JSON or a curl, Python, or Node.js example.", "ID|latest"},
		{"path", "Print a saved output path for reuse in an edit.", "ID|latest [VARIANT]"},
		{"export", "Write the verified original image bytes to a file or pipe.", "ID|latest [VARIANT]"},
		{"remove", "Forget one record and keep the image files.", "ID|latest"},
		{"clear", "Forget all records in this project and keep the image files.", ""},
	} {
		sub := &cli.Command{Name: spec.name, Usage: spec.usage, ArgsUsage: spec.args, Action: runImageHistory}
		if spec.name == "list" {
			sub.Flags = imageHistoryListFlags()
		}
		if spec.name == "recipe" {
			sub.Flags = []cli.Flag{&cli.StringFlag{Name: "language", Value: "json", Usage: "Export json, curl, python or node."}}
		}
		if spec.name == "clear" {
			sub.Flags = []cli.Flag{&cli.BoolFlag{Name: "yes", Usage: "Confirm clearing image history for this project."}}
		}
		cmd.Commands = append(cmd.Commands, sub)
	}
	return cmd
}
func imageHistoryListFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "pager", Local: true, Usage: "Read local image history in your terminal pager."},
		&cli.BoolFlag{Name: "browse", Local: true, Usage: "Browse local image history with your terminal pager."},
	}
}

func runImageHistory(ctx context.Context, c *cli.Command) error {
	action := c.Name
	if action == "history" {
		action = "list"
	}
	args := c.Args().Slice()
	want := 1
	if action == "list" || action == "clear" {
		want = 0
	}
	if len(args) < want || len(args) > want && !((action == "path" || action == "export") && len(args) == 2) {
		return imageSavingFailure("Check the arguments with images history --help.", nil)
	}
	format := c.Root().String("format")
	if format != "" && format != "auto" && format != "text" && format != "json" || c.Root().String("transform") != "" || c.Root().Bool("raw-output") {
		return imageSavingFailure("Image history supports text or JSON output.", nil)
	}
	if action == "clear" && !c.Bool("yes") {
		return imageSavingFailure("Confirm clearing this project's local history with images history clear --yes.", nil)
	}
	if action == "list" && c.Bool("pager") && c.IsSet("browse") && !c.Bool("browse") {
		return cli.Exit(imageSavingFailure("--pager and --browse=false cannot be combined", nil), 2)
	}
	store, err := imageHistoryFor(c)
	if err != nil {
		return imageSavingFailure("Could not locate private image history.", err)
	}
	entries, err := store.list(ctx, true)
	if err != nil {
		return imageSavingFailure("Could not read private image history.", err)
	}
	out := imageCommandWriter(c)
	switch action {
	case "list":
		if format == "json" {
			return writeHistoryJSON(out, entries, "")
		}
		terminal := cliterminal.IsWriterTerminal(out)
		write := func(dst io.Writer) error {
			if len(entries) == 0 {
				_, err := fmt.Fprintln(dst, "No saved image history for this project.")
				return err
			}
			if format != "text" && terminal {
				return printTerminalImageHistory(dst, c, entries)
			}
			for _, e := range entries {
				prompt := imageHistoryString(e.Request, "prompt")
				if _, err := fmt.Fprintf(dst, "%s  %s  %s  %d image(s)  %q\n", e.ID, e.Created.Local().Format("2006-01-02 15:04"), e.Operation, len(e.Files), prompt); err != nil {
					return err
				}
			}
			return nil
		}
		if terminal && (c.Bool("pager") || c.Bool("browse")) {
			return clioutput.StreamToPager("Image history", func(file *os.File) error { return write(file) })
		}
		return write(out)
	case "clear":
		if err = store.clear(ctx, entries); err != nil {
			return imageSavingFailure("Could not clear every local history record. Saved images are kept.", err)
		}
		return printHistoryOutcome(out, format, "cleared", len(entries))
	}
	selector := args[0]
	if selector == "latest" {
		if len(entries) == 0 {
			return imageSavingFailure("No saved image history for this project.", nil)
		}
		selector = entries[0].ID
	}
	for _, e := range entries {
		if e.ID != selector {
			continue
		}
		switch action {
		case "show":
			return writeHistoryJSON(out, e, "  ")
		case "recipe":
			if e.IncompleteRecipe {
				return imageSavingFailure("Some inputs were private or supplied on stdin. Use history show to inspect the saved settings.", nil)
			}
			if format == "json" && c.String("language") != "json" {
				return imageSavingFailure("Use the default output format for executable examples.", nil)
			}
			if c.String("language") == "json" {
				return writeHistoryJSON(out, e.Request, "  ")
			}
			return writeHistoryRecipe(out, e, c.String("language"))
		case "path", "export":
			index := 1
			if len(args) == 2 {
				index, err = strconv.Atoi(args[1])
				if err != nil {
					return clihelp.MissingInput(imageSavingFailure("Choose a numeric image variant starting at 1.", nil))
				}
			}
			file, err := e.variant(index)
			if err != nil {
				return imageSavingFailure(err.Error(), err)
			}
			if action == "export" {
				if cliterminal.IsWriterTerminal(out) || format == "json" {
					return imageSavingFailure("Redirect the original image bytes to a file or pipe using the default output format.", nil)
				}
				if err := exportHistoryResult(ctx, out, file); err != nil {
					return imageSavingFailure("Could not export the original image. Check that the saved file still matches the record.", err)
				}
				return nil
			}
			if err := copyHistoryResult(ctx, io.Discard, file); err != nil {
				return imageSavingFailure("The saved image is missing, unreadable, or changed.", err)
			}
			if format == "json" {
				return writeHistoryJSON(out, file.Path, "")
			}
			// A path containing control characters is safe to print as JSON or to pipe.
			if cliterminal.IsWriterTerminal(out) {
				_, err = fmt.Fprintf(out, "%q\n", file.Path)
			} else {
				_, err = fmt.Fprintln(out, file.Path)
			}
			return err
		case "remove":
			if err = store.remove(e.ID); err != nil && !errors.Is(err, os.ErrNotExist) {
				return imageSavingFailure("Could not remove this local history record.", err)
			}
			return printHistoryOutcome(out, format, "removed", 1)
		}
	}
	return imageSavingFailure("No matching image history ID in this project. Use images history list.", nil)
}

// Escape terminal controls in JSON string values while preserving their decoded values.
func writeHistoryJSON(out io.Writer, value any, indent string) error {
	var display strings.Builder
	dst := out
	terminal := cliterminal.IsWriterTerminal(out)
	if terminal {
		dst = &display
	}
	enc := json.NewEncoder(dst)
	enc.SetIndent("", indent)
	if err := enc.Encode(value); err != nil || !terminal {
		return err
	}
	return readable.WriteText(out, display.String())
}

func printTerminalImageHistory(out io.Writer, command *cli.Command, entries []imageHistoryEntry) error {
	width := 80
	if file, ok := imageCommandWriter(command).(interface{ Fd() uintptr }); ok {
		if columns, _, err := term.GetSize(file.Fd()); err == nil && columns > 0 {
			width = columns
		}
	}
	for i, entry := range entries {
		prompt := imagePickerLine(imageHistoryString(entry.Request, "prompt"))
		if strings.TrimSpace(prompt) == "" {
			prompt = "Untitled image"
		}
		count := "images"
		if len(entry.Files) == 1 {
			count = "image"
		}
		// Keep selectors complete so people can copy them from a narrow terminal.
		selector := entry.ID
		if i == 0 {
			selector = "latest"
		}
		metadata := fmt.Sprintf("%s · %d %s · %s", entry.Created.Local().Format("Jan 2, 2006 15:04"),
			len(entry.Files), count, imagePickerLine(entry.Operation))
		if ansi.StringWidth(metadata)+len(selector)+5 > width {
			metadata += "\n  " + selector
		} else {
			metadata += " · " + selector
		}
		if _, err := fmt.Fprintf(out, "%s\n  %s\n", ansi.Truncate(prompt, width, "…"), metadata); err != nil {
			return err
		}
	}
	root := command.Root()
	invocation := clihelp.DisplayInvocation(root)
	var repeatOptions bool
	if request.HasProfileSelection(root) {
		args, omit := request.NextCommandOptions(root)
		repeatOptions = omit
		for _, arg := range args {
			name, value, _ := strings.Cut(arg, "=")
			plain, _ := cliterminal.QuoteProperties(value)
			if (name == "--profile" || name == "--organization" || name == "--project") && (plain || value == "") {
				invocation += " " + arg
			} else {
				repeatOptions = true
			}
		}
	} else {
		for _, flag := range []string{"project", "organization", "base-url", "header", "api-key"} {
			if !imageConnectionOverride(root, flag) {
				continue
			}
			// Project identifiers can be replayed. Keep endpoints and credentials out of receipts.
			if flag == "project" || flag == "organization" {
				value := root.String(flag)
				if plain, _ := cliterminal.QuoteProperties(value); plain || value == "" {
					invocation += " --" + flag + "=" + value
					continue
				}
			}
			repeatOptions = true
		}
	}
	if repeatOptions {
		if _, err := fmt.Fprintln(out, "\nRepeat your connection options with this command."); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(out, "\n%s images history path latest\n", invocation)
	return err
}

func printHistoryOutcome(out io.Writer, format, action string, n int) error {
	if format == "json" {
		return json.NewEncoder(out).Encode(map[string]int{action: n})
	}
	_, err := fmt.Fprintf(out, "History records %s: %d. Saved images are kept.\n", action, n)
	return err
}
func imageHistoryString(request map[string]json.RawMessage, key string) string {
	var s string
	if json.Unmarshal(request[key], &s) == nil {
		return s
	}
	return strings.TrimSpace(string(request[key]))
}
