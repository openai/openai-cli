package manpages

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	docs "github.com/urfave/cli-docs/v3"
	"github.com/urfave/cli/v3"
)

// Configure installs manpage generation on the generated command tree. Assembly
// supplies the shared receipt policy; this feature owns rendering and file cleanup.
func Configure(root *cli.Command, reportReceipt func(*cli.Command, string) error) {
	command := root.Command("@manpages")
	if command == nil || command.Action == nil {
		return
	}
	for _, flag := range command.Flags {
		if flag, ok := flag.(*cli.BoolFlag); ok && flag.Name == "text" {
			// The generated text and gzip flags both claim -z. Preserve the CLI's
			// established meaning of -z as gzip, including -z=false.
			flag.Aliases = slices.DeleteFunc(flag.Aliases, func(alias string) bool { return alias == "z" })
		}
	}
	command.Action = func(_ context.Context, command *cli.Command) error {
		// cli-docs increases Markdown heading depth for each command level.
		// Deep subgroups exceed Markdown's six levels. Render a flat copy
		// with full command paths, without changing the runtime tree.
		documented := *root
		documented.Commands = manpageCommands(root.Commands, "")
		manpage, err := docs.ToManWithSection(&documented, 1)
		if err != nil {
			return err
		}

		dir := command.String("output")
		folder, err := manpageFolder(filepath.Clean(dir))
		if err != nil {
			return &localcommands.LocalError{Message: "Could not create the manpage folder for --output. Check the destination path and permissions.", Cause: err}
		}
		defer folder.Close()
		writingStarted := false
		writeFile := func(name string, compressed bool) error {
			if err := saveManpage(folder, name, manpage, compressed); err != nil {
				var local *localcommands.LocalError
				if errors.As(err, &local) {
					return err
				}
				message := "Could not create a manpage file for --output. Check the destination path and permissions."
				if writingStarted {
					message += " Some manpage files may be incomplete; check them before using them."
				}
				return &localcommands.LocalError{Message: message, Cause: err}
			}
			writingStarted = true
			return nil
		}
		if command.Bool("text") {
			if err := writeFile("openai.1", false); err != nil {
				return err
			}
		}
		if command.Bool("gzip") {
			if err := writeFile("openai.1.gz", true); err != nil {
				return err
			}
		}
		if !command.Bool("text") && !command.Bool("gzip") {
			return nil
		}
		return reportReceipt(command, "Wrote manpages to "+dir)
	}
}

// ConfigureHelp adds local documentation after the inherited flag labels have been installed.
func ConfigureHelp(root *cli.Command) {
	command := root.Command("@manpages")
	if command == nil {
		return
	}
	// A bare @word is PowerShell splatting. Quotes also work in POSIX shells and cmd.exe.
	command.Usage = "Generate the OpenAI CLI man page."
	command.UsageText = `openai "@manpages" [-o DIRECTORY] [--text] [--gzip=false]`
	if command.Metadata == nil {
		command.Metadata = map[string]any{}
	}
	const quiet = "Use --quiet to suppress the completion message."
	command.Metadata["help-content"] = clihelp.Content{
		Description: "By default, the CLI writes man/man1/openai.1.gz. " +
			"Use --text to also write openai.1 or --gzip=false to skip the compressed file.",
		GlobalOptionsNote: quiet,
		InheritedFlagHelp: map[string]string{
			"quiet":        quiet,
			"format-error": "", "transform-error": "",
		},
		Examples: []clihelp.Example{{Description: "Write the man page under docs/man1:", Command: `"@manpages" --output docs`}},
	}
	labels, _ := command.Metadata["help-flag-labels"].([]clihelp.FlagLabel)
	command.Metadata["help-flag-labels"] = append(labels, clihelp.FlagLabel{Owner: command, Names: []string{"output"}, Label: "DIRECTORY"})
	command.Metadata["help-flag-usages"] = []clihelp.FlagUsage{
		{Owner: command, Names: []string{"output"}, Usage: "Parent directory for the man1 folder."},
		{Owner: command, Names: []string{"gzip"}, Usage: "Write the compressed openai.1.gz file."},
		{Owner: command, Names: []string{"text"}, Usage: "Write the uncompressed openai.1 file."},
	}
}

// Pin both output directories before creating files. OpenRoot alone would
// follow a link at the root itself.
func manpageFolder(dir string) (*os.Root, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	parent, err := checkedDirectory(info, dir, os.OpenRoot)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	if err := parent.Mkdir("man1", 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	info, err = parent.Lstat("man1")
	if err != nil {
		return nil, err
	}
	return checkedDirectory(info, "man1", parent.OpenRoot)
}

func checkedDirectory(info os.FileInfo, name string, open func(string) (*os.Root, error)) (*os.Root, error) {
	if !info.IsDir() {
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
	}
	root, err := open(name)
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		root.Close()
		return nil, &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
	}
	return root, nil
}

func saveManpage(folder *os.Root, name, manpage string, compressed bool) error {
	mode := os.FileMode(0666)
	info, err := folder.Lstat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case !info.Mode().IsRegular():
		return &os.PathError{Op: "open", Path: name, Err: os.ErrInvalid}
	case info.Mode().Perm()&0222 == 0:
		return &os.PathError{Op: "open", Path: name, Err: os.ErrPermission}
	default:
		mode = info.Mode().Perm()
	}
	// Write a fresh file so replacing an existing page never truncates
	// another name for the same file.
	tmp := ".openai-manpage-" + rand.Text()
	file, err := folder.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if err := writeManpageFile(file, manpage, compressed); err != nil {
		folder.Remove(tmp)
		return err
	}
	if err := folder.Rename(tmp, name); err != nil {
		folder.Remove(tmp)
		return err
	}
	return nil
}

// writeManpageFile owns file and finishes compression before closing it.
func writeManpageFile(file io.WriteCloser, manpage string, compressed bool) (err error) {
	defer func() {
		err = errors.Join(err, file.Close())
		if err != nil {
			err = &localcommands.LocalError{
				Message: "Could not finish writing manpages for --output. Some files may be incomplete. Check the destination path and permissions.",
				Cause:   err,
			}
		}
	}()
	var written int
	if compressed {
		writer := gzip.NewWriter(file)
		defer func() { err = errors.Join(err, writer.Close()) }()
		written, err = writer.Write([]byte(manpage))
	} else {
		written, err = io.WriteString(file, manpage)
	}
	if err == nil && written != len(manpage) {
		err = io.ErrShortWrite
	}
	return err
}

func manpageCommands(commands []*cli.Command, prefix string) []*cli.Command {
	var result []*cli.Command
	for _, command := range commands {
		if command.Hidden {
			continue
		}
		copy := *command
		copy.Name = prefix + command.Name
		copy.Aliases = make([]string, len(command.Aliases))
		for i, alias := range command.Aliases {
			copy.Aliases[i] = prefix + alias
		}
		copy.Commands = nil
		result = append(result, &copy)
		result = append(result, manpageCommands(command.Commands, copy.Name+" ")...)
	}
	return result
}
