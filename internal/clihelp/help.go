// Package clihelp owns local onboarding, help-topic routing, and safe command
// recovery. Feature commands supply complete guidance through command metadata.
package clihelp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

const setupHelp = `{{$guide := setupGuide .}}{{$run := $guide.AfterKeyEntry}}Set up your API key

1. CREATE A KEY
   https://platform.openai.com/settings/organization/api-keys

2. ENTER IT IN YOUR SHELL
{{if or $guide.Full (eq $guide.Shell "bash") (eq $guide.Shell "zsh")}}   Bash or zsh{{if $guide.Full}} (macOS / Linux){{end}}
     Run this line, paste your key (hidden), then press Enter:
       {{suggestFor . "read -rs OPENAI_API_KEY" "bash" "zsh"}}
     Then run this line so the CLI can read the key:
       {{suggestFor . "export OPENAI_API_KEY" "bash" "zsh"}}
       {{suggestFor . "printf '\\n'" "bash" "zsh"}}

{{end}}{{if or $guide.Full (eq $guide.Shell "fish")}}   Fish
     Run this line, paste your key (hidden), then press Enter:
       {{suggestFor . "read --silent --global --export OPENAI_API_KEY" "fish"}}

{{end}}{{if or $guide.Full (eq $guide.Shell "pwsh")}}   PowerShell{{if $guide.Full}} (Windows, macOS, or Linux){{end}}
{{if or $guide.Full $guide.StartPowerShell}}     From Command Prompt (cmd.exe), run {{suggestFor . "powershell" "cmd"}} first.
     Continue in that PowerShell session.
{{end}}     Run this line, paste your key (hidden), then press Enter:
       {{suggestFor . "$openaiKey = Read-Host \"API key\" -AsSecureString" "pwsh"}}
     Then run these lines:
       {{suggestFor . "$env:OPENAI_API_KEY = [System.Net.NetworkCredential]::new(\"\", $openaiKey).Password" "pwsh"}}
       {{suggestFor . "Remove-Variable openaiKey" "pwsh"}}

{{end}}{{if $guide.Full}}   Windows command examples use PowerShell syntax. In cmd.exe, run
   openai from PATH or .\openai.exe from the folder containing the CLI.

{{end}}   These steps set the key for this shell session. A new window needs it again.

3. TRY A COMMAND
{{if $run}}   {{suggest . (printf "%s models list" $run)}}
{{else}}   Run the same executable with models list.
{{end}}

{{if $guide.Full}}ALREADY HAVE A KEY?
   An HTTP 401 means the server did not accept authentication.
   It does not identify which credential or setting caused the failure.
   Enter the appropriate key again using the hidden-input steps above.
   Keep the key in the same shell session where you run the CLI.
   A supplied --api-key overrides OPENAI_API_KEY, even when its value is empty.
   Remove that override if you want to use the environment key.

   For organization administration commands, use OPENAI_ADMIN_KEY instead of
   OPENAI_API_KEY in the steps above. --admin-api-key overrides OPENAI_ADMIN_KEY.
   Ask an organization owner for an admin key or the required access.

   Match --project and --organization to the key's project and organization.
   Their environment settings are OPENAI_PROJECT_ID and OPENAI_ORG_ID.
   Explicit values, including empty values, override those environment settings.

   A supplied --header Authorization overrides key options.
   OPENAI_CUSTOM_HEADERS can also configure Authorization; key options can replace it.
   Check the error's guidance before changing these settings.
   Custom endpoints can require different credentials. Check their authentication instructions.

This is a guide only. No key has been entered or checked by showing this page.

Admin key setup:
{{if $run}}   {{suggest . (printf "%s help setup admin" $run)}}
{{else}}   Use the same executable with help setup admin.
{{end}}{{else}}TROUBLESHOOTING AND OTHER SHELLS
{{if $run}}   {{suggest . (printf "%s help --all setup" $run)}}
{{else}}   Use the same executable with help --all setup.
{{end}}{{end}}
`

// Configure keeps onboarding in CLI help, never in a shell startup file or
// an API command's output. Normalize help before Run so the framework still
// owns parsing, parent links and rendering, while help skips request setup.
// Commands marked "local-help" only display guidance. Existing authored guides
// remain intact, with "local-help-full" preferred when supplied.
func Configure(root *cli.Command, args []string) ([]string, bool, error) {
	installSubcommandHelp()
	root.CustomRootCommandHelpTemplate = commandHelpTemplate
	if root.Metadata == nil {
		root.Metadata = map[string]any{}
	}
	invocation, needsQuote, explicitPath := resolveInvocation(root.Name, args)
	root.Metadata["help-recovery-path"] = explicitPath
	// The usage header identifies the program. Runnable examples still use the
	// resolved invocation so an explicit path cannot refer to another install.
	delete(root.Metadata, "help-display-invocation")
	if filepath.IsAbs(invocation) {
		base := filepath.Base(invocation)
		if base == root.Name || runtime.GOOS == "windows" && strings.EqualFold(base, root.Name+".exe") {
			root.Metadata["help-display-invocation"] = root.Name
		}
	}
	root.Metadata["help-control-launcher"] = len(args) > 0 && (unsafeHelpLauncher(args[0]) || invocation != args[0] && unsafeHelpLauncher(invocation))
	delete(root.Metadata, "help-native-invocation")
	delete(root.Metadata, "help-executable-path")
	if root.Metadata["help-control-launcher"] == true {
		// Never display raw control or direction-changing characters in command titles.
		// Runnable help examples obtain shell-specific quoting from ShellInvocations.
		invocation, needsQuote = root.Name, false
		root.Metadata["help-display-invocation"] = root.Name
	}
	if needsQuote {
		name := invocation
		root.Metadata["help-executable-path"] = name
		invocation = quoteInvocation(name, root.Name)
		root.Metadata["help-native-invocation"] = quoteNativeInvocation(context.Background(), name, invocation)
	}
	root.Metadata["help-invocation"] = invocation
	delete(root.Metadata, "help-all")
	root.Metadata["help-welcome"] = len(args) <= 1
	delete(root.Metadata, "help-selected-command")
	delete(root.Metadata, "help-selected-flag")
	delete(root.Metadata, "help-inputs")
	if root.Command("help") == nil {
		root.Commands = append(root.Commands, &cli.Command{
			Name: "help", Usage: "Get command help or see help piping for shell examples", HideHelpCommand: true,
			Metadata:           map[string]any{"help-command-section": "Help", "help-command-rank": 100000, "help-topic-command": true},
			CustomHelpTemplate: `{{call (index .Root.Metadata "complete-help")}}`,
			Flags:              []cli.Flag{&cli.BoolFlag{Name: "all", Usage: "Show the full command reference", HideDefault: true, Hidden: true}},
			Action:             showHelpTopics,
			Commands: []*cli.Command{{
				Name: "setup", Usage: "Learn how to enter your API key", HideHelpCommand: true,
				Metadata:           map[string]any{"help-guide": true, "help-detailed-guide": true},
				CustomHelpTemplate: setupHelp,
				Action: func(_ context.Context, command *cli.Command) error {
					if command.Args().Present() {
						return cli.Exit("Setup help takes no additional arguments.", 3)
					}
					cli.HelpPrinter(command.Root().Writer, setupHelp, command)
					return nil
				},
			}, pipingGuide(), permissionsGuide()},
		})
		requestSetup := root.Before
		root.Before = func(ctx context.Context, command *cli.Command) (context.Context, error) {
			// Inspect parsed command selection, never arbitrary token values.
			if command.Args().First() == "help" || requestSetup == nil {
				return ctx, nil
			}
			return requestSetup(ctx, command)
		}
	}
	if help := root.Command("help"); help != nil && help.Metadata["help-topic-command"] == true {
		for _, declared := range help.Flags {
			if flag, ok := declared.(*cli.BoolFlag); ok && flag.Name == "all" {
				// urfave retains IsSet between runs. Reset this flag before choosing a help mode.
				*flag = cli.BoolFlag{Name: "all", Usage: "Show the full command reference", HideDefault: true, Hidden: true}
			}
		}
	}
	configureCommandHelp(root, root.Metadata["help-invocation"].(string), "")
	if len(args) <= 1 {
		// The framework renders the welcome screen for an eligible terminal.
		return []string{root.Name, "--help"}, true, nil
	}
	if args[1] == "__complete" {
		return args, false, nil
	}
	if normalized, help := normalizeHelpFlag(root, args); help {
		return normalized, true, nil
	}
	current := root
	commandStart := -1
	for i := 1; i < len(args); i++ {
		arg := args[i]
		// On a leaf, "help" can be a filename or another positional operand.
		// Only resource groups accept the help-command shorthand.
		if arg == "help" && len(current.Commands) > 0 {
			// Use the parsed help action for both spellings. It resolves topics
			// after global flags are parsed, so failures honor error formatting.
			// Keep root-only flags before help. Move its token before the
			// resource path; inherited flags and their values retain order.
			helpAt := i
			if commandStart >= 0 {
				helpAt = commandStart
			}
			out := append(append([]string(nil), args[:helpAt]...), "help")
			out = append(out, args[helpAt:i]...)
			literal := false
			for j := i + 1; j < len(args); j++ {
				topic := args[j]
				literal = literal || topic == "--"
				if !literal && (topic == "--help" || topic == "-h" || topic == "--h") {
					continue
				}
				out = append(out, topic)
				if !literal && strings.HasPrefix(topic, "-") {
					name, _, assigned := strings.Cut(strings.TrimLeft(topic, "-"), "=")
					if flag, ok := declaredFlag(root, name).(cli.DocGenerationFlag); ok && flag.TakesValue() && !assigned && j+1 < len(args) {
						// A flag value may itself spell a help switch or delimiter.
						j++
						out = append(out, args[j])
					}
				}
			}
			return out, true, nil
		}
		// Flags and values remain entirely under the framework parser. In
		// particular, --prompt "help" must never turn a request into help.
		if arg == "--help" || arg == "-h" || arg == "--h" {
			return args, true, nil
		}
		if local, _ := current.Metadata["local-help"].(bool); local && arg == "--all" {
			continue
		}
		if strings.HasPrefix(arg, "-") {
			// Traverse known root flags inherited by command groups. Their values
			// may themselves say "help"; skip those values without parsing them.
			if arg != "--" && (current == root || len(current.Commands) > 0) {
				name, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
				if flag := declaredFlag(root, name); flag != nil {
					if local, ok := flag.(cli.LocalFlag); current != root && ok && local.IsLocal() {
						return args, false, nil
					}
					if doc, ok := flag.(cli.DocGenerationFlag); ok {
						if doc.TakesValue() && !assigned {
							i++
							if i >= len(args) {
								return args, false, nil
							}
						}
						continue
					}
				}
			}
			return args, false, nil
		}
		if arg == "" {
			continue
		}
		next := current.Command(arg)
		if next == nil {
			return args, false, nil
		}
		if current == root {
			commandStart = i
		}
		current = next
	}
	if local, _ := current.Metadata["local-help"].(bool); local {
		// These commands only display guidance. Let the framework's help path
		// skip request configuration, even when that configuration is broken.
		return append(append([]string(nil), args...), "--help"), true, nil
	}
	if len(current.Commands) > 0 && current.Action == nil {
		return append(append([]string(nil), args...), "--help"), true, nil
	}
	return args, false, nil
}

func declaredFlag(command *cli.Command, name string) cli.Flag {
	for _, flag := range command.Flags {
		if slices.Contains(flag.Names(), name) {
			return flag
		}
	}
	return nil
}

// Move authentic help switches behind the declared command path. The framework
// still parses every option and value; this scan never rewrites request values.
func normalizeHelpFlag(root *cli.Command, args []string) ([]string, bool) {
	chain := []*cli.Command{root}
	remove := map[int]bool{}
	var supplied map[cli.Flag]bool
	help, legacy, all := false, false, false
	completionOption := false
	subjectIndex := -1
	commandStart := -1
	unknown := false
	end := len(args)
	for i := 1; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			end = i
			break
		}
		current := chain[len(chain)-1]
		spelling, value, assigned := strings.Cut(arg, "=")
		if spelling == "--help" || spelling == "-h" || spelling == "--h" {
			if assigned {
				enabled, err := strconv.ParseBool(value)
				if err != nil || !enabled {
					// Preserve false values, invalid values, and mixed true/false
					// flag precedence exactly as the framework handles them.
					return args, false
				}
			}
			remove[i], help = true, true
			if !assigned && i == len(args)-2 && current.CustomHelpTemplate == commandHelpTemplate {
				subjectIndex = i + 1
			}
			continue
		}
		if strings.HasPrefix(arg, "-") {
			name, value, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			var found cli.Flag
			var owner *cli.Command
			for j := len(chain) - 1; j >= 0 && found == nil; j-- {
				owner = chain[j]
				flag := declaredFlag(owner, name)
				if local, ok := flag.(cli.LocalFlag); owner != current && ok && local.IsLocal() {
					continue
				}
				found = flag
				if found != nil && owner.Name == "@completion" {
					completionOption = true
				}
			}
			if found == nil && current == root && (spelling == "--all" || spelling == "-all") {
				all = true
				if assigned {
					var err error
					if all, err = strconv.ParseBool(value); err != nil {
						return args, false
					}
				}
				remove[i], legacy = true, true
				continue
			}
			if i == subjectIndex && !assigned {
				// Only consume an advertised spelling in the final argument.
				// All other options and values still belong to the parser.
				// urfave registers the root version flag later, during Run.
				if found == nil && current == root && !root.HideVersion && root.Version != "" && cli.VersionFlag != nil {
					names := cli.VersionFlag.Names()
					if slices.Contains(names, name) && declaredFlag(root, names[0]) == nil {
						found, owner = cli.VersionFlag, root
					}
				}
				prefix := "--"
				if len(name) == 1 {
					prefix = "-"
				}
				if visible, ok := found.(cli.VisibleFlag); ok && visible.IsVisible() && spelling == prefix+name &&
					(current.Name != "@completion" || owner == current) {
					root.Metadata["help-selected-flag"] = helpFlagSelection{owner, name}
					remove[i] = true
					continue
				}
			}
			doc, ok := found.(cli.DocGenerationFlag)
			if !ok {
				return args, false
			}
			if doc.TakesValue() && !assigned {
				i++
				if i >= len(args) {
					return args, false
				}
			}
			// A flag can retain IsSet across runs. Keep only declarations seen
			// on this invocation, excluding inherited flags and help subjects.
			if owner == current && current != root {
				if supplied == nil {
					supplied = make(map[cli.Flag]bool)
				}
				supplied[found] = true
			}
			continue
		}
		if arg == "help" && len(current.Commands) > 0 {
			// The dedicated help action retains its established topic parsing.
			return args, false
		}
		if arg == "" {
			continue
		}
		if commandStart < 0 {
			commandStart = i
		}
		if unknown {
			continue
		}
		next := current.Command(arg)
		if next == nil {
			if current != root && len(current.VisibleCommands()) == 0 {
				// Leaf operands are filenames or other request data. Keep them
				// intact while looking for a genuine help switch later on.
				continue
			}
			unknown = true
			continue
		}
		chain = append(chain, next)
		supplied = nil
	}
	// Missing-input diagnostics render the same overview as explicit help.
	// Retain the declarations without selecting help or changing dispatch.
	current := chain[len(chain)-1]
	if root.Metadata != nil {
		root.Metadata["help-inputs"] = commandInputs{command: current, flags: supplied}
	}
	if !help {
		return args, false
	}
	out := make([]string, 0, len(args)+1)
	for i, arg := range args[:end] {
		if unknown && i == commandStart {
			// Explicit help keeps unknown topics as errors; the framework
			// otherwise ignores them when help came from a flag.
			out = append(out, "help")
		}
		if !remove[i] {
			out = append(out, arg)
		}
	}
	if unknown {
		out = append(out, args[end:]...)
		return out, true
	}
	out = append(out, "--help")
	out = append(out, args[end:]...)
	if legacy {
		root.Metadata["help-all"] = all
	} else if completionOption {
		// Explicit completion options request their reference, including safe setup previews.
		root.Metadata["help-all"] = true
	}
	root.Metadata["help-selected-command"] = current
	return out, true
}

// Resolve the installed flag so the reference reflects aliases kept by urfave.
type helpFlagSelection struct {
	owner *cli.Command
	name  string
}

func requestedHelpFlag(command *cli.Command) cli.Flag {
	metadata := command.Root().Metadata
	if metadata["help-selected-command"] != command {
		return nil
	}
	selection, ok := metadata["help-selected-flag"].(helpFlagSelection)
	if !ok {
		return nil
	}
	return declaredFlag(selection.owner, selection.name)
}

var subcommandHelpOnce sync.Once

// urfave's group-help path does not consult CustomHelpTemplate. Honor it here
// as its command-help path does, retaining the existing renderer otherwise.
func installSubcommandHelp() {
	subcommandHelpOnce.Do(func() {
		printer := cli.HelpPrinter
		cli.HelpPrinter = func(writer io.Writer, template string, data any) {
			if command, ok := data.(*cli.Command); ok {
				if notice := legacyHelpNotice(command); notice != "" {
					_, _ = fmt.Fprintln(writer, notice)
				}
				if command.Metadata["help-guide"] == true {
					var text strings.Builder
					printer(&text, template, data)
					_, _ = io.WriteString(writer, formatGuide(command, text.String()))
					return
				}
			}
			printer(writer, template, data)
		}
		commandHelp := cli.ShowCommandHelp
		cli.ShowCommandHelp = func(ctx context.Context, command *cli.Command, name string) error {
			target, selected := command.Root().Metadata["help-selected-command"].(*cli.Command)
			if !selected || target != command {
				return commandHelp(ctx, command, name)
			}
			// urfave interprets the first positional operand as another help
			// topic. A real help flag already selected this declared command.
			if command == command.Root() {
				return cli.ShowRootCommandHelp(command)
			}
			return commandHelp(ctx, command.Lineage()[1], command.Name)
		}
		customPrinter := cli.HelpPrinterCustom
		cli.HelpPrinterCustom = func(out io.Writer, template string, data any, functions map[string]any) {
			local := make(map[string]any, len(functions)+3)
			for name, function := range functions {
				local[name] = function
			}
			local["setupGuide"] = setupGuide
			local["suggest"] = commandsuggest.Record
			local["suggestFor"] = recordForShells
			customPrinter(out, template, data, local)

		}
		fallback := cli.ShowSubcommandHelp
		cli.ShowSubcommandHelp = func(command *cli.Command) error {
			if _, configured := command.Root().Metadata["help-invocation"]; !configured || command.CustomHelpTemplate == "" {
				return fallback(command)
			}
			cli.HelpPrinter(command.Root().Writer, command.CustomHelpTemplate, command)
			return nil
		}
	})
}

func unsafeHelpLauncher(name string) bool {
	_, control := terminal.QuoteProperties(name)
	return control || !utf8.ValidString(name)
}

// ShellInvocations returns the current executable in the destination shell and in Bash.
// Without a known shell, a control-bearing filename has no safe runnable spelling.
func ShellInvocations(root *cli.Command, invocation, shell string) (native, bash string) {
	quote := terminal.ShellQuoter(shell)
	name, _ := root.Metadata["help-executable-path"].(string)
	if root.Metadata["help-control-launcher"] == true {
		if quote == nil {
			return "", ""
		}
		var err error
		name, err = os.Executable()
		if err != nil || !utf8.ValidString(name) {
			return "", ""
		}
	}
	native = invocation
	if cached, ok := root.Metadata["help-native-invocation"].(string); ok {
		native = cached
	}
	if name == "" {
		return native, filepath.ToSlash(invocation)
	}
	return quoteShellPath(name, native, shell)
}

// RecoveryInvocation preserves an explicitly invoked path even when ordinary help
// abbreviates that installation to openai. A shell function can shadow the bare name.
func RecoveryInvocation(root *cli.Command, shell string) string {
	if path, _ := root.Metadata["help-recovery-path"].(string); path != "" {
		native, _ := quoteShellPath(path, quoteInvocation(path, ""), shell)
		return native
	}
	native, _ := ShellInvocations(root, DisplayInvocation(root), shell)
	return native
}

func quoteShellPath(name, native, shell string) (string, string) {
	bash := terminal.ShellQuote(filepath.ToSlash(name))
	switch shell {
	case "bash", "zsh":
		native = bash
	case "pwsh":
		native = "& " + terminal.PowerShellQuote(name)
	case "fish":
		native = terminal.FishQuote(name)
	}
	return native, bash
}

func fullReferenceRequested(command *cli.Command) bool {
	root := command.Root()
	if help := root.Command("help"); help != nil && help.IsSet("all") {
		return help.Bool("all")
	}
	all, _ := root.Metadata["help-all"].(bool)
	return all
}

// Use the same shell-specific executable spelling as completion help.
func fullReferenceCommand(command *cli.Command, invocation, path string) string {
	shell := terminal.ParentShell(context.Background())
	native, _ := ShellInvocations(command.Root(), invocation, shell)
	if native == "" || !ShellSafeCommandPath(command) {
		return ""
	}
	return strings.TrimSpace(native + " help --all " + shellHelpTopic(path, shell))
}

func shellHelpTopic(path, shell string) string {
	if path == "@completion" {
		return completionTopic(shell)
	}
	if path == "@manpages" {
		return `"@manpages"`
	}
	return path
}

func legacyHelpNotice(command *cli.Command) string {
	root := command.Root()
	invocation, configured := root.Metadata["help-invocation"].(string)
	// Completion uses --all for its local flag reference.
	if !configured || command.Name == "@completion" || command.Metadata["help-detailed-guide"] == true || root.Metadata["help-control-launcher"] == true {
		return ""
	}
	_, legacy := root.Metadata["help-all"].(bool)
	if help := root.Command("help"); help != nil {
		legacy = legacy || help.IsSet("all")
	}
	content, _ := command.Metadata["help-content"].(Content)
	if !legacy || (command != root && command.CustomHelpTemplate == commandHelpTemplate) || content.InheritedFlagHelp != nil {
		return ""
	}
	var path []string
	for _, item := range command.Lineage() {
		if item != root && item.Name != "help" {
			path = append([]string{item.Name}, path...)
		}
	}
	return "Use " + strings.TrimSpace(invocation+" help "+strings.Join(path, " ")) + "; --all is no longer needed."
}

func showHelpTopics(ctx context.Context, command *cli.Command) error {
	root := command.Root()
	parent, target := root, root
	topics := command.Args().Slice()
	for i, topic := range topics {
		next := target.Command(topic)
		if next == nil || !allowsHelpTopic(next) || topic == "help" {
			return &UnknownTopicError{Parent: target, Topic: topic, Remaining: append([]string(nil), topics[i+1:]...)}
		}
		parent, target = target, next
	}
	if target == root {
		return cli.ShowRootCommandHelp(root)
	}
	return cli.ShowCommandHelp(ctx, parent, target.Name)
}

// WriteCommandHelp renders the selected command's normal help at the actual
// diagnostic destination. It does not run command parsing or a help pager.
func WriteCommandHelp(ctx context.Context, command *cli.Command, out io.Writer) error {
	root := command.Root()
	previous := root.Writer
	// The framework's help printer does not report errors from its writer.
	capture := &helpOutput{Writer: out}
	root.Writer = capture
	defer func() { root.Writer = previous }()
	if command == root {
		return errors.Join(cli.ShowRootCommandHelp(command), capture.err)
	}
	return errors.Join(cli.ShowCommandHelp(ctx, command.Lineage()[1], command.Name), capture.err)
}

type helpOutput struct {
	io.Writer
	err error
}

func (w *helpOutput) Fd() uintptr {
	if file, ok := w.Writer.(interface{ Fd() uintptr }); ok {
		return file.Fd()
	}
	return ^uintptr(0)
}

func (w *helpOutput) Write(data []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.Writer.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	w.err = err
	return n, err
}

// UnknownTopicError retains the last valid group for safe local recovery guidance.
// Presenters can suggest declared commands without echoing an untrusted topic.
type UnknownTopicError struct {
	Parent    *cli.Command
	Topic     string
	Remaining []string
}

func (e *UnknownTopicError) Error() string {
	return fmt.Sprintf("Unknown help topic %q.", e.Topic)
}

func (*UnknownTopicError) ExitCode() int { return 3 }

// Documented utilities and compatibility aliases can be requested explicitly.
func allowsHelpTopic(command *cli.Command) bool {
	compatibility, _ := command.Metadata["command-compatibility-alias"].(bool)
	return !command.Hidden || compatibility || command.Name == "@completion" || command.Name == "@manpages"
}

func quoteNativeInvocation(ctx context.Context, name, defaultInvocation string) string {
	switch terminal.ParentShell(ctx) {
	case "pwsh":
		return "& " + terminal.PowerShellQuote(name)
	case "fish":
		return terminal.FishQuote(name)
	default:
		return defaultInvocation
	}
}

// Invocation returns a copyable executable name for help examples without
// interpreting argv as shell syntax or displaying terminal controls.
func Invocation(fallback string, args []string) string {
	name, needsQuote, _ := resolveInvocation(fallback, args)
	if unsafeHelpLauncher(name) {
		return fallback
	}
	if needsQuote {
		return quoteInvocation(name, fallback)
	}
	return name
}

func resolveInvocation(fallback string, args []string) (string, bool, string) {
	if len(args) == 0 || args[0] == "" {
		return fallback, false, ""
	}
	name := args[0]
	if strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fallback, false, ""
	}
	if base := strings.TrimSuffix(filepath.Base(name), ".exe"); base != fallback {
		// Preview builds can have different names. Trust that spelling only
		// when it identifies this process, never an arbitrary argv[0]. Resolve
		// bare names so shell builtins and keywords cannot intercept them.
		running, err := os.Executable()
		if err != nil {
			return fallback, false, ""
		}
		if filepath.Base(name) == name {
			name, err = exec.LookPath(name)
			if err == nil {
				name, err = filepath.Abs(name)
			}
		}
		if err != nil || !sameExecutable(name, running) {
			return fallback, false, ""
		}
	}
	// go run uses either a temporary executable or a cached executable under
	// <two hex digits>/<64 hex digits>-d. Neither path is a stable invocation.
	dir := filepath.Dir(name)
	cacheKey, cachedGoRun := strings.CutSuffix(filepath.Base(dir), "-d")
	cachedGoRun = cachedGoRun && len(cacheKey) == 64 && strings.Trim(cacheKey, "0123456789abcdef") == "" && filepath.Base(filepath.Dir(dir)) == cacheKey[:2]
	temporaryGoRun := filepath.Base(dir) == "exe" && strings.HasPrefix(filepath.Base(filepath.Dir(dir)), "b") && strings.Contains(filepath.ToSlash(name), "/go-build")
	if temporaryGoRun || cachedGoRun {
		if _, err := os.Stat("cmd/" + fallback + "/main.go"); err == nil {
			return "go run ./cmd/" + fallback, false, ""
		}
		return fallback, false, ""
	}
	// Installed commands need no directory prefix when PATH selects this same
	// executable. Keep the invoked path for local builds or other installations.
	// Relative matches can come from Go's implicit current-directory lookup
	// when execerrdot=0, which does not match PowerShell's command lookup.
	if installed, err := exec.LookPath(fallback); err == nil && filepath.IsAbs(installed) &&
		sameExecutable(name, installed) && !hasPowerShellScriptOnPath(fallback) {
		if filepath.Base(name) != name && !unsafeHelpLauncher(name) {
			return fallback, false, name
		}
		return fallback, false, ""
	}
	// PowerShell can supply an absolute argv[0] even for .\openai.exe. When
	// already in the executable's folder, use the relative form accepted by
	// both PowerShell and cmd.exe, including folders containing spaces.
	if filepath.IsAbs(name) {
		if local, err := filepath.Abs(filepath.Base(name)); err == nil && sameExecutable(name, local) {
			if runtime.GOOS == "windows" {
				name = `.\` + filepath.Base(name)
			} else {
				name = "./" + filepath.Base(name)
			}
		}
	}
	needsQuoting := strings.IndexFunc(name, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._:-", r) || runtime.GOOS == "windows" && r == '\\')
	}) >= 0
	return name, needsQuoting, ""
}

func hasPowerShellScriptOnPath(name string) bool {
	// PowerShell can discover .ps1 commands that exec.LookPath misses, including
	// scripts without a Unix executable bit and dangling symlinks. Keep the full
	// path whenever one is present, since shell command precedence differs.
	for _, directory := range filepath.SplitList(os.Getenv("PATH")) {
		if info, err := os.Lstat(filepath.Join(directory, name+".ps1")); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

func sameExecutable(first, second string) bool {
	a, err := os.Stat(first)
	if err != nil {
		return false
	}
	b, err := os.Stat(second)
	return err == nil && os.SameFile(a, b)
}
