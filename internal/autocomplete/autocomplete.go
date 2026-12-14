package autocomplete

import (
	"context"
	"embed"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

type CompletionStyle string

const (
	CompletionStyleZsh        CompletionStyle = "zsh"
	CompletionStyleBash       CompletionStyle = "bash"
	CompletionStylePowershell CompletionStyle = "pwsh"
	CompletionStyleFish       CompletionStyle = "fish"
)

type renderCompletion func(cmd *cli.Command, appName string) (string, error)

var (
	//go:embed shellscripts
	autoCompleteFS embed.FS

	shellCompletions = map[CompletionStyle]renderCompletion{
		"bash": func(c *cli.Command, appName string) (string, error) {
			b, err := autoCompleteFS.ReadFile("shellscripts/bash_autocomplete.bash")
			return strings.ReplaceAll(string(b), "__APPNAME__", appName), err
		},
		"fish": func(c *cli.Command, appName string) (string, error) {
			b, err := autoCompleteFS.ReadFile("shellscripts/fish_autocomplete.fish")
			return strings.ReplaceAll(string(b), "__APPNAME__", appName), err
		},
		"pwsh": func(c *cli.Command, appName string) (string, error) {
			b, err := autoCompleteFS.ReadFile("shellscripts/pwsh_autocomplete.ps1")
			return strings.ReplaceAll(string(b), "__APPNAME__", appName), err
		},
		"zsh": func(c *cli.Command, appName string) (string, error) {
			b, err := autoCompleteFS.ReadFile("shellscripts/zsh_autocomplete.zsh")
			return strings.ReplaceAll(string(b), "__APPNAME__", appName), err
		},
	}
)

func OutputCompletionScript(ctx context.Context, cmd *cli.Command) error {
	if cmd.IsSet("suggestions-adapter") {
		if cmd.Args().Len() != 0 || cmd.IsSet("picker") || cmd.IsSet("suggestions") ||
			cmd.IsSet("suggestions-double-tab") || cmd.IsSet("suggestions-click") || cmd.IsSet("suggestions-only") {
			return cli.Exit("--suggestions-adapter cannot be combined with a shell argument or completion options", 1)
		}
		adapter, err := renderSuggestionAdapter(cmd.String("suggestions-adapter"))
		if err != nil {
			return cli.Exit(err, 1)
		}
		if _, err := io.WriteString(cmd.Writer, adapter); err != nil {
			return cli.Exit(err, 1)
		}
		return nil
	}
	if cmd.Bool("suggestions-only") && (!cmd.Bool("suggestions") || cmd.Bool("picker")) {
		err := cli.Exit("--suggestions-only requires --suggestions and cannot include --picker", 1)
		if !cmd.IsSet("suggestions") && !cmd.Bool("picker") {
			return clihelp.MissingInput(err)
		}
		return err
	}
	if cmd.Bool("suggestions-double-tab") && !cmd.Bool("suggestions") {
		err := cli.Exit("--suggestions-double-tab requires --suggestions", 1)
		if !cmd.IsSet("suggestions") {
			return clihelp.MissingInput(err)
		}
		return err
	}
	if cmd.Bool("suggestions-click") && !cmd.Bool("suggestions") {
		err := cli.Exit("--suggestions-click requires --suggestions", 1)
		if !cmd.IsSet("suggestions") {
			return clihelp.MissingInput(err)
		}
		return err
	}
	if cmd.Bool("suggestions-click") && (cmd.Args().Len() != 1 || cmd.Args().First() != "zsh") {
		err := cli.Exit("click insertion currently supports zsh with a local Kitty adapter", 1)
		if cmd.Args().Len() == 0 {
			return &clihelp.MissingInputError{Cause: err, Message: "Specify zsh for --suggestions-click."}
		}
		return err
	}
	shells := make([]CompletionStyle, 0, len(shellCompletions))
	for k := range shellCompletions {
		shells = append(shells, k)
	}

	if cmd.Args().Len() == 0 {
		return clihelp.MissingInput(cli.Exit(fmt.Sprintf("no shell provided for completion command. available shells are %+v", shells), 1))
	}
	s := CompletionStyle(cmd.Args().First())

	renderCompletion, ok := shellCompletions[s]
	if !ok {
		return cli.Exit(fmt.Sprintf("unknown shell %s, available shells are %+v", s, shells), 1)
	}

	var completionScript string
	var err error
	if !cmd.Bool("suggestions-only") {
		completionScript, err = renderCompletion(cmd, cmd.Root().Name)
		if err != nil {
			return cli.Exit(err, 1)
		}
	}
	if cmd.Bool("picker") {
		picker, err := renderPickerCompletion(s, cmd.Root().Name)
		if err != nil {
			return cli.Exit(err, 1)
		}
		completionScript += "\n" + picker
	}
	if cmd.Bool("suggestions") {
		suggestions, err := renderSuggestionCompletion(s, cmd.Root().Name, cmd.Bool("suggestions-double-tab"))
		if err != nil {
			return cli.Exit(err, 1)
		}
		completionScript += "\n" + suggestions
	}
	if cmd.Bool("suggestions-click") {
		clicks, err := renderSuggestionClickCompletion(cmd.Root().Name)
		if err != nil {
			return cli.Exit(err, 1)
		}
		completionScript += "\n" + clicks
	}
	if cmd.Bool("suggestions") {
		// Persistent loaders accept only complete, compatible generation.
		completionScript += "\n# openai-cli-suggestions-complete v1\n"
	}

	_, err = cmd.Writer.Write([]byte(completionScript))
	if err != nil {
		return cli.Exit(err, 1)
	}

	return nil
}

type ShellCompletion struct {
	Name  string
	Usage string
}

func NewShellCompletion(name string, usage string) ShellCompletion {
	return ShellCompletion{Name: name, Usage: usage}
}

// NewValueCompletions creates completion records for values without descriptions.
func NewValueCompletions(names []string) []ShellCompletion {
	choices := make([]ShellCompletion, len(names))
	for i, name := range names {
		choices[i].Name = name
	}
	return choices
}

type ShellCompletionBehavior int

const (
	ShellCompletionBehaviorDefault       ShellCompletionBehavior = iota
	ShellCompletionBehaviorFile                                  = 10
	ShellCompletionBehaviorNoComplete                            = 11
	ShellCompletionBehaviorFileOrStdin                           = 12
	ShellCompletionBehaviorJSONReference                         = 13
	ShellCompletionBehaviorSchemaValue                           = 14
	ShellCompletionBehaviorFileOrStdout                          = 15
)

type CompletionResult struct {
	Completions []ShellCompletion
	Behavior    ShellCompletionBehavior
	// FileValuePrefix is emitted only for an assigned file value. Shells use it
	// to distinguish --file=path from a separated path that contains an equals.
	FileValuePrefix string
	// Older adapters cannot preserve paths for newly enabled file values.
	requiresFileValueSupport bool
	// Static flag values use adapter capabilities for quoting and descriptions.
	staticValues     bool
	offersStdinPath  bool
	offersStdoutPath bool
	jsonFlag         cli.Flag
}

func isFlag(arg string) bool {
	return strings.HasPrefix(arg, "-")
}

func findFlag(flags []cli.Flag, arg string) *cli.Flag {
	name := strings.TrimLeft(arg, "-")
	for _, flag := range flags {
		if vf, ok := flag.(cli.VisibleFlag); ok && !vf.IsVisible() {
			continue
		}

		if slices.Contains(flag.Names(), name) {
			return &flag
		}
	}
	return nil
}

// Completion walks commands before their parent links are initialized. Keep
// the lineage explicitly to include persistent flags and respect local aliases.
func completionFlags(lineage []*cli.Command) []cli.Flag {
	var flags []cli.Flag
	seen := make(map[string]bool)
	for i := len(lineage) - 1; i >= 0; i-- {
		for _, flag := range lineage[i].Flags {
			if i != len(lineage)-1 {
				local, ok := flag.(cli.LocalFlag)
				if !ok || local.IsLocal() || slices.ContainsFunc(flag.Names(), func(name string) bool { return seen[name] }) {
					continue
				}
			}
			flags = append(flags, flag)
			for _, name := range flag.Names() {
				seen[name] = true
			}
		}
	}
	return flags
}

func findChild(cmd *cli.Command, name string) *cli.Command {
	for _, c := range cmd.Commands {
		// Hidden compatibility routes are still valid when explicitly typed.
		// Prefix completion below requires a colon to expose these names.
		compatibility, _ := c.Metadata["command-compatibility-alias"].(bool)
		if (!c.Hidden || compatibility) && slices.Contains(c.Names(), name) {
			return c
		}
	}
	return nil
}

type shellCompletionBuilder struct {
	completionStyle CompletionStyle
}

func (scb *shellCompletionBuilder) createFromCommand(input string, command *cli.Command, result []ShellCompletion) []ShellCompletion {
	usage := command.Usage
	if required, _ := command.Metadata[request.AdminCredentialsRequiredMetadata].(bool); required {
		usage = "Admin API key required; " + usage
	}
	matchingNames := make([]string, 0, len(command.Names()))

	for _, name := range command.Names() {
		if strings.HasPrefix(name, input) {
			matchingNames = append(matchingNames, name)
		}
	}

	if scb.completionStyle == CompletionStyleBash {
		index := strings.LastIndex(input, ":") + 1
		if index > 0 {
			for _, name := range matchingNames {
				result = append(result, NewShellCompletion(name[index:], usage))
			}
			return result
		}
	}

	for _, name := range matchingNames {
		result = append(result, NewShellCompletion(name, usage))
	}
	return result
}

func (scb *shellCompletionBuilder) createFromFlag(input string, flag *cli.Flag, result []ShellCompletion) []ShellCompletion {
	matchingNames := make([]string, 0, len((*flag).Names()))

	for _, name := range (*flag).Names() {
		withPrefix := ""
		if len(name) == 1 {
			withPrefix = "-" + name
		} else {
			withPrefix = "--" + name
		}

		if strings.HasPrefix(withPrefix, input) {
			matchingNames = append(matchingNames, withPrefix)
		}
	}

	usage := ""
	if dgf, ok := (*flag).(cli.DocGenerationFlag); ok {
		usage = dgf.GetUsage()
	}

	for _, name := range matchingNames {
		result = append(result, NewShellCompletion(name, usage))
	}

	return result
}

func GetCompletions(completionStyle CompletionStyle, root *cli.Command, args []string) CompletionResult {
	result := getAllPossibleCompletions(completionStyle, root, args)

	// Until the current word contains a colon, offer each command group prefix once.
	if !result.staticValues && len(args) > 0 && !strings.Contains(args[len(args)-1], ":") {
		foundNames := make(map[string]bool, len(result.Completions))
		filteredCompletions := make([]ShellCompletion, 0, len(result.Completions))

		for _, completion := range result.Completions {
			name := completion.Name
			firstColonIndex := strings.Index(name, ":")
			if firstColonIndex > -1 {
				name = name[0:firstColonIndex]
				completion.Name = name
				completion.Usage = ""
			}

			if !foundNames[name] {
				foundNames[name] = true
				filteredCompletions = append(filteredCompletions, completion)
			}
		}

		result.Completions = filteredCompletions
	}

	return result
}

func getAllPossibleCompletions(completionStyle CompletionStyle, root *cli.Command, args []string) CompletionResult {
	builder := shellCompletionBuilder{completionStyle: completionStyle}
	completions := make([]ShellCompletion, 0)
	if len(args) == 0 {
		for _, child := range completionCommands(root) {
			completions = builder.createFromCommand("", child, completions)
		}
		return CompletionResult{Completions: completions, Behavior: ShellCompletionBehaviorDefault}
	}

	current := args[len(args)-1]
	preceding := args[0 : len(args)-1]
	cmd := root
	lineage := []*cli.Command{root}
	flags := completionFlags(lineage)
	help := root.Command("help")
	localHelp := false
	if help != nil {
		localHelp, _ = help.Metadata["help-topic-command"].(bool)
	}
	helpTopics, literal := false, false
	positionalCount := 0
	var usedFlags []cli.Flag
	i := 0
	for i < len(preceding) {
		arg := preceding[i]

		if arg == "--" && !literal {
			literal = true
			i++
			continue
		}
		if isFlag(arg) && !literal {
			name, value, assigned := strings.Cut(arg, "=")
			flag := findFlag(flags, name)
			// Accept the typed legacy help flag without offering it in discovery.
			if flag == nil && helpTopics && (name == "--all" || name == "-all") {
				for _, declared := range help.Flags {
					legacy, ok := declared.(*cli.BoolFlag)
					if !ok || legacy.Name != "all" || !slices.Contains(flags, declared) {
						continue
					}
					if assigned {
						if _, err := strconv.ParseBool(value); err != nil {
							break
						}
					}
					flag = &declared
					break
				}
			}
			if flag == nil {
				return CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
			}
			usedFlags = append(usedFlags, *flag)
			if docFlag, ok := (*flag).(cli.DocGenerationFlag); ok && docFlag.TakesValue() && !assigned {
				if i == len(preceding)-1 {
					return flagValueCompletion(root, cmd, usedFlags, *flag, unquoteStaticValue(current, completionStyle), "", completionStyle)
				}
				i += 2
			} else {
				i++
			}
		} else {
			fileFlag, _ := cmd.Metadata["completion-positional-file"].(string)
			if fileFlag != "" && !helpTopics && (literal || arg == "") {
				positionalCount++
				i++
				continue
			}
			if arg == "" {
				i++
				continue
			}
			if localHelp && arg == "help" && !helpTopics && len(cmd.Commands) > 0 {
				helpTopics = true
				flags = completionFlags([]*cli.Command{root, help})
				i++
				continue
			}
			child := findChild(cmd, arg)
			// Zsh retains quotes on preceding words. The documented setup
			// command is traversable when typed, but stays out of discovery.
			if cmd == root && !helpTopics && (arg == "@completion" ||
				completionStyle == CompletionStyleZsh && (arg == "'@completion'" || arg == `"@completion"`)) {
				child = root.Command("@completion")
			}
			if helpTopics && cmd == root {
				if guide := findChild(help, arg); guide != nil {
					child = guide
				}
			}
			if helpTopics && arg == "help" {
				child = nil
			}
			if child != nil {
				cmd = child
				positionalCount = 0
				lineage = append(lineage, child)
				if !helpTopics {
					flags = completionFlags(lineage)
				}
			} else if helpTopics || len(cmd.Commands) > 0 {
				// A failed group traversal must not offer commands from its parent.
				return CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
			} else {
				positionalCount++
			}
			i++
		}
	}

	// Some shells retain quotes around the current argument. Only opt known
	// static values into this path; file and free-form completion stay unchanged.
	if !literal {
		if unquoted := unquoteStaticValue(current, completionStyle); unquoted != current && isFlag(unquoted) {
			if name, value, assigned := strings.Cut(unquoted, "="); assigned {
				if flag := findFlag(flags, name); flag != nil {
					if _, ok := (*flag).(cli.DocGenerationFlag); ok {
						// Quotes inside the outer argument are literal value data.
						result := flagValueCompletion(root, cmd, usedFlags, *flag, value, name+"=", completionStyle)
						if len(result.Completions) != 0 {
							return result
						}
					}
				}
			}
		}
	}

	// Complete assigned values before matching flag names.
	if isFlag(current) && !literal {
		if name, value, assigned := strings.Cut(current, "="); assigned {
			result := CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
			if flag := findFlag(flags, name); flag != nil {
				if _, ok := (*flag).(cli.DocGenerationFlag); ok {
					result = flagValueCompletion(root, cmd, usedFlags, *flag, unquoteStaticValue(value, completionStyle), name+"=", completionStyle)
					if result.Behavior == ShellCompletionBehaviorFile {
						result.FileValuePrefix = name + "="
						result.requiresFileValueSupport = true
					}
				}
			}
			return result
		}
	}

	if isFlag(current) && !literal {
		for _, flag := range flags {
			if !clihelp.SuggestFlag(cmd, flag) {
				continue
			}
			if vf, ok := flag.(cli.VisibleFlag); ok && !vf.IsVisible() {
				continue
			}
			completions = builder.createFromFlag(current, &flag, completions)
		}
	}

	if profile, _ := cmd.Metadata["completion-profile-name"].(bool); profile && !helpTopics && !literal && !isFlag(current) && positionalCount == 0 {
		return profileNameCompletion(root, usedFlags, unquoteStaticValue(current, completionStyle), "", completionStyle)
	}

	// Metadata opts one positional path into its existing alternate file flag.
	// Keep flag-value completion above and help-topic traversal unchanged.
	fileFlag, _ := cmd.Metadata["completion-positional-file"].(string)
	if fileFlag != "" && !helpTopics && (literal || !isFlag(current)) {
		if positionalCount == 0 {
			if flag := findFlag(flags, fileFlag); flag != nil && !slices.Contains(usedFlags, *flag) {
				result := flagValueCompletion(root, cmd, usedFlags, *flag, current, "", completionStyle)
				if result.Behavior == ShellCompletionBehaviorFile {
					result.requiresFileValueSupport = true
					return result
				}
			}
		}
		return CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
	}

	// Keep compatibility aliases out of discovery unless a colon requests them.
	colonPrefix := strings.Contains(current, ":")
	children := completionCommands(cmd)
	if helpTopics && cmd == root {
		children = slices.DeleteFunc(children, func(child *cli.Command) bool { return child == help })
		children = append(children, clihelp.VisibleCommands(help)...)
	}
	for _, child := range children {
		completions = builder.createFromCommand(current, child, completions)
	}
	for _, child := range cmd.Commands {
		compatibility, _ := child.Metadata["command-compatibility-alias"].(bool)
		if child.Hidden && compatibility && colonPrefix {
			completions = builder.createFromCommand(current, child, completions)
		}
	}

	return CompletionResult{
		Completions: completions,
		Behavior:    ShellCompletionBehaviorDefault,
	}
}

func flagValueCompletion(root, selected *cli.Command, usedFlags []cli.Flag, flag cli.Flag, prefix, assignment string, style CompletionStyle) CompletionResult {
	values, _ := root.Metadata["completion-flag-values"].(map[cli.Flag][]ShellCompletion)
	choices, registered := values[flag]
	// Overrides apply only to this selected command and the actual root flag.
	// A same-name local flag must keep its own completion contract.
	overrides, _ := selected.Metadata["completion-root-flag-values"].(map[string][]string)
	for _, rootFlag := range root.Flags {
		if rootFlag == flag {
			if rootFlag.Names()[0] == "profile" {
				return profileNameCompletion(root, usedFlags, prefix, assignment, style)
			}
			if override, ok := overrides[rootFlag.Names()[0]]; ok {
				choices = NewValueCompletions(override)
				registered = true
			}
			break
		}
	}
	// Handwritten choices may narrow a schema or describe an individual value.
	if !registered {
		if provider, ok := flag.(interface{ CompletionValuesForPrefix(string) []string }); ok {
			matches := provider.CompletionValuesForPrefix(prefix)
			if len(matches) != 0 {
				completions := NewValueCompletions(matches)
				for i := range completions {
					completions[i].Name = assignment + completions[i].Name
				}
				return CompletionResult{Completions: completions, Behavior: ShellCompletionBehaviorSchemaValue, staticValues: true, jsonFlag: flag}
			}
		}
	}
	if result := matchingValues(choices, prefix, assignment, style); len(result.Completions) != 0 {
		return result
	}
	if provider, ok := flag.(interface {
		CompletionPath() requestflag.CompletionPath
	}); ok {
		path := provider.CompletionPath()
		switch path {
		case requestflag.CompletionPathFile, requestflag.CompletionPathFileOrStdout:
			return CompletionResult{
				Behavior: ShellCompletionBehaviorFile, requiresFileValueSupport: true,
				offersStdoutPath: path == requestflag.CompletionPathFileOrStdout,
			}
		}
	}
	if wrapped, ok := flag.(interface{ CLIStringFlag() *cli.StringFlag }); ok {
		flag = wrapped.CLIStringFlag()
	}
	if file, ok := flag.(interface{ IsFileInput() bool }); ok && file.IsFileInput() {
		return CompletionResult{Behavior: ShellCompletionBehaviorFile, requiresFileValueSupport: true}
	}
	if file, ok := flag.(*cli.StringFlag); ok && file.TakesFile {
		return CompletionResult{Behavior: ShellCompletionBehaviorFile, offersStdinPath: file == request.RequestFileFlag(selected)}
	}
	return CompletionResult{Behavior: ShellCompletionBehaviorNoComplete, jsonFlag: flag}
}

// Zsh and Fish retain current-word quotes. Bash and PowerShell already decode
// that layer. Remove it once for static matching, without evaluating syntax.
func unquoteStaticValue(value string, style CompletionStyle) string {
	if style != CompletionStyleZsh && style != CompletionStyleFish ||
		len(value) == 0 || value[0] != '\'' && value[0] != '"' {
		return value
	}
	quote := value[:1]
	return strings.TrimSuffix(value[1:], quote)
}

func completionCommands(command *cli.Command) []*cli.Command {
	children := clihelp.VisibleCommands(command)
	// The framework omits help from VisibleCommands. Preserve its completion
	// aliases without adding framework-specific helpers to the printed index.
	if help := command.Command("help"); help != nil && !help.Hidden {
		children = append(children, help)
	}
	return children
}

func ExecuteShellCompletion(ctx context.Context, cmd *cli.Command) error {
	root := cmd.Root()
	args := root.Args().Slice()[1:]
	// Current adapters preserve shell word boundaries. Older loaded adapters
	// can still send colon fragments, so retain their reconstruction fallback.
	if os.Getenv("OPENAI_CLI_COMPLETION_PRESERVE_WORDS") != "1" {
		args = rebuildColonSeparatedArgs(args)
	}

	var completionStyle CompletionStyle
	if style, ok := os.LookupEnv("COMPLETION_STYLE"); ok {
		switch style {
		case "bash":
			completionStyle = CompletionStyleBash
		case "zsh":
			completionStyle = CompletionStyleZsh
		case "pwsh":
			completionStyle = CompletionStylePowershell
		case "fish":
			completionStyle = CompletionStyleFish
		default:
			return cli.Exit("COMPLETION_STYLE must be set to 'bash', 'zsh', 'pwsh', or 'fish'", 1)
		}
	} else {
		return cli.Exit("COMPLETION_STYLE must be set to 'bash', 'zsh', 'pwsh', 'fish'", 1)
	}

	// Bash/fish pass a separator. Zsh sends only the user's tokens, so its
	// leading -- may be a flag prefix or the user's end-of-options marker.
	// Keep the separator form accepted by direct PowerShell backend callers.
	if completionStyle != CompletionStyleZsh && len(args) > 0 && args[0] == "--" {
		args = args[1:]
	} else if completionStyle == CompletionStylePowershell && len(args) > 1 {
		name := strings.ReplaceAll(strings.Trim(args[0], `"'`), `\`, "/")
		name = name[strings.LastIndex(name, "/")+1:]
		if strings.EqualFold(strings.TrimSuffix(strings.ToLower(name), ".exe"), root.Name) {
			args = args[1:]
		}
	}

	result := GetCompletions(completionStyle, root, args)
	noCompletion := CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
	// A refreshed adapter supplies its own directory and the decoded word at the cursor.
	if directory := os.Getenv("OPENAI_CLI_COMPLETION_JSON_CWD"); directory != "" && len(args) > 0 {
		if operand, ok := jsonReferenceOperand(args[len(args)-1]); ok &&
			result.Behavior != ShellCompletionBehaviorFile && result.Behavior != ShellCompletionBehaviorFileOrStdin {
			reference := jsonReferencePath(operand, strings.TrimSuffix(args[len(args)-1], operand))
			if flag, ok := result.jsonFlag.(interface{ AcceptsNestedReferences([]byte) bool }); ok && reference != nil && flag.AcceptsNestedReferences(reference.document) {
				records := reference.records(directory, completionStyle)
				if len(records) > 0 {
					// Shells that automatically end a sole match can offer a complete operand.
					if _, err := fmt.Fprintln(cmd.Writer, "!"+string(reference.document[len(operand):])); err != nil {
						return err
					}
				}
				for _, record := range records {
					// A nonempty record also represents an exact filename match.
					if _, err := fmt.Fprintln(cmd.Writer, record); err != nil {
						return err
					}
				}
				return cli.Exit("", ShellCompletionBehaviorJSONReference)
			}
			// An @ in a key or ordinary text can still match a schema value. An empty
			// JSON-reference response suppresses shell filename fallback when that menu is unavailable.
			if result.Behavior != ShellCompletionBehaviorSchemaValue {
				return cli.Exit("", ShellCompletionBehaviorJSONReference)
			}
			noCompletion.Behavior = ShellCompletionBehaviorJSONReference
		}
	}
	// Adapters advertise this only for their backend call. Older binaries ignore
	// the marker; older loaded adapters keep their existing completion behavior.
	if result.Behavior == ShellCompletionBehaviorSchemaValue && os.Getenv("OPENAI_CLI_COMPLETION_SCHEMA_VALUES") != "1" {
		result = noCompletion
	}
	if result.requiresFileValueSupport && os.Getenv("OPENAI_CLI_COMPLETION_FILE_VALUES") != "1" {
		result = CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
	}
	if result.staticValues && (completionStyle == CompletionStyleBash || completionStyle == CompletionStyleZsh) && os.Getenv("OPENAI_CLI_COMPLETION_STATIC_VALUES") != "1" {
		result = noCompletion
	}
	if completionStyle == CompletionStyleBash && result.staticValues {
		// Readline's filename mode appends '/' when a replacement is a directory.
		// The adapter supplies the assignment part included in its replacement.
		// Only static values use this safeguard; commands and flags stay unchanged.
		prefix := os.Getenv("OPENAI_CLI_COMPLETION_BASH_VALUE_PREFIX")
		// Launch wrappers can change directories before invoking the CLI.
		directory := os.Getenv("OPENAI_CLI_COMPLETION_BASH_CWD")
		for _, completion := range result.Completions {
			if info, err := os.Stat(filepath.Join(directory, prefix+completion.Name)); err == nil && info.IsDir() {
				// Filtering one choice could select an unintended alternative.
				result = noCompletion
				break
			}
		}
	}
	if result.offersStdinPath && os.Getenv("OPENAI_CLI_COMPLETION_STDIN_PATH") == "1" {
		value := strings.TrimPrefix(args[len(args)-1], result.FileValuePrefix)
		if value == "" || value == "-" {
			result.Behavior = ShellCompletionBehaviorFileOrStdin
		}
	}
	if result.offersStdoutPath && os.Getenv("OPENAI_CLI_COMPLETION_SCHEMA_VALUES") == "1" {
		value := strings.TrimPrefix(args[len(args)-1], result.FileValuePrefix)
		if value == "" || value == "-" {
			result.Behavior = ShellCompletionBehaviorFileOrStdout
		}
	}
	if result.FileValuePrefix != "" {
		if _, err := fmt.Fprintln(cmd.Writer, result.FileValuePrefix); err != nil {
			return err
		}
	}

	descriptions := os.Getenv("OPENAI_CLI_COMPLETION_DESCRIPTIONS") == "1"
	for _, completion := range result.Completions {
		name := completion.Name
		if completionStyle == CompletionStyleFish && result.Behavior == ShellCompletionBehaviorSchemaValue && len(args) > 0 {
			name = fishArrayAssignment(result.jsonFlag, args[len(args)-1], name)
		}
		if completionStyle == CompletionStyleZsh && result.Behavior != ShellCompletionBehaviorSchemaValue {
			name = strings.ReplaceAll(name, ":", "\\:")
		}
		// Shell adapters split on newlines and tabs. Keep API prose within one
		// record and escape terminal controls before they reach the menu.
		usage := readable.Text(strings.Join(strings.Fields(completion.Usage), " "))
		if sentence, _, found := strings.Cut(usage, ". "); found {
			usage = sentence + "."
		}
		if result.staticValues && !descriptions {
			usage = ""
		}
		if completionStyle == CompletionStyleZsh && usage != "" {
			name += ":" + usage
		} else if usage != "" && (completionStyle == CompletionStyleFish || completionStyle == CompletionStylePowershell && descriptions) {
			name += "\t" + usage
		}
		if _, err := fmt.Fprintln(cmd.Writer, name); err != nil {
			return err
		}
	}
	return cli.Exit("", int(result.Behavior))
}

// Fish appends an escaped closing bracket to an unquoted --flag=[ prefix.
// A space before the array makes Fish replace the whole token and escape both
// brackets. Only use this spelling when the flag parses the same value.
func fishArrayAssignment(flag cli.Flag, current, candidate string) string {
	name, prefix, assigned := strings.Cut(current, "=")
	if !assigned || !isFlag(name) || !strings.HasPrefix(prefix, "[") || strings.ContainsAny(prefix, "\\'\"]") {
		return candidate
	}
	value, ok := strings.CutPrefix(candidate, name+"=")
	if !ok || !strings.HasPrefix(value, prefix) || !requestflag.EquivalentCompletionArguments(flag, value, " "+value) {
		return candidate
	}
	return name + "= " + value
}

// rebuildColonSeparatedArgs supports older adapters that send standalone colon
// fragments. Current adapters must preserve word boundaries before calling the
// backend: a literal ":" value cannot be distinguished from a split colon here.
// A trailing colon alone never joins the next argument; it may end a flag value.
//
// Example: `rebuildColonSeparatedArgs(["a", "b", ":", "c", "d"])` => `["a", "b:c", "d"]`
func rebuildColonSeparatedArgs(args []string) []string {
	if len(args) == 0 {
		return args
	}

	result := []string{}
	i := 0

	for i < len(args) {
		current := args[i]

		for i+1 < len(args) && args[i+1] == ":" {
			current += ":"
			i++
			if i+1 < len(args) && args[i+1] != ":" {
				current += args[i+1]
				i++
			}
		}

		result = append(result, current)
		i++
	}

	return result
}

func matchingValues(choices []ShellCompletion, prefix, assignment string, style CompletionStyle) CompletionResult {
	var completions []ShellCompletion
	for _, value := range choices {
		if strings.HasPrefix(value.Name, prefix) {
			// Readline replaces the word after '='. Other adapters replace the
			// complete assigned argument through their existing value protocol.
			if style != CompletionStyleBash {
				value.Name = assignment + value.Name
			}
			completions = append(completions, value)
		}
	}
	if len(completions) != 0 {
		return CompletionResult{
			Completions:  completions,
			staticValues: true,
		}
	}
	return CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
}
