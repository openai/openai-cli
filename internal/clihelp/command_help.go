package clihelp

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// Content supplies complete handwritten guidance without changing command behavior.
// Command examples omit the executable; the renderer supplies the safe invocation.
type Content struct {
	Summary           string
	CompactNote       string     // Operational guidance for the first page of a large command.
	SearchFilters     []cli.Flag // Optional filters to show separately from the common flags.
	InputNote         string
	Description       string
	Examples          []Example
	BashExamples      bool   // Examples explicitly labeled for Bash or zsh keep their authored shell syntax.
	GlobalOptionsNote string // Overview of local output behavior.
	// A nil map uses the standard inherited flag references. A scoped command
	// lists its relevant flags; an empty value keeps the flag's standard reference.
	InheritedFlagHelp map[string]string
	Notes             string
}

type Example struct {
	Description string
	Command     string
}

const requestPipeNote = "Use --request-file - to wait for piped JSON or YAML. Automatic detection can miss delayed input."

const commandHelpTemplate = `{{call (index .Metadata "complete-help")}}`

// Configure callbacks now, but enumerate flags only when the framework renders help.
// Parent links, inherited flags, and automatic help flags do not exist here yet.
func configureCommandHelp(command *cli.Command, invocation, path string) {
	if command.Metadata == nil {
		command.Metadata = map[string]any{}
	}
	command.Metadata["help-path"] = path
	command.Metadata["complete-help"] = func() string {
		width := helpNavigationWidth(command)
		return commandHelpAtWidths(command, invocation, path, min(width, 79), width)
	}
	if full, _ := command.Metadata["local-help-full"].(string); full != "" {
		command.CustomHelpTemplate = full
	} else if command.CustomHelpTemplate == "" && allowsHelpTopic(command) {
		command.CustomHelpTemplate = commandHelpTemplate
	}
	for _, child := range command.Commands {
		configureCommandHelp(child, invocation, strings.TrimSpace(path+" "+child.Name))
	}
}

func commandContent(command *cli.Command, path string) (Content, bool) {
	content, supplied := command.Metadata["help-content"].(Content)
	if !supplied {
		content = Content{Description: command.Description, Examples: examples[strings.ReplaceAll(path, ":", " ")]}
	}
	return content, supplied
}

// Render action prerequisites separately from the searchable description.
// Common permission terms can otherwise hide unrelated search results.
func writePermissionNote(out *strings.Builder, command *cli.Command, width int) {
	note, _ := command.Metadata["help-permission-note"].(string)
	if note == "" && command.Metadata[request.AdminCredentialsRequiredMetadata] == true {
		note = "Set OPENAI_ADMIN_KEY for OpenAI requests."
	}
	if note != "" {
		out.WriteByte('\n')
		out.WriteString(wrapPlainDescription(terminalProse(note), "  ", width))
	}
}

func commandHelpAtWidth(command *cli.Command, invocation, path string, width int) string {
	return commandHelpAtWidths(command, invocation, path, width, width)
}

func commandHelpAtWidths(command *cli.Command, invocation, path string, width, navigationWidth int) string {
	var out strings.Builder
	style := commandHelpStyle(command)
	heading := func(text string) string { return style.render(style.section, text) }
	name := strings.TrimSpace(invocation + " " + path)
	usage := command.Usage
	if path == "" {
		usage = "Use the OpenAI API from your terminal."
	}
	content, supplied := commandContent(command, path)
	if flag := requestedHelpFlag(command); flag != nil {
		if content.InheritedFlagHelp == nil || slices.Contains(command.Flags, flag) {
			return flagList(command, []cli.Flag{flag}, width)
		}
		for _, name := range flag.Names() {
			if guidance, ok := content.InheritedFlagHelp[name]; ok {
				if guidance == "" {
					return flagList(command, []cli.Flag{flag}, width)
				}
				return wrapDescription(guidance, "  ", width)
			}
		}
	}
	if path == "@completion" {
		return completionHelp(command, invocation, width, navigationWidth)
	}
	plainUsage := terminalProse(usage)
	summary := terminalProse(content.Summary)
	// Every action has the same overview, regardless of how many flags or
	// descriptions it declares. Groups keep their child-command navigation.
	if path != "" && command != command.Root() && len(VisibleCommands(command)) == 0 &&
		!fullReferenceRequested(command) && command.CustomHelpTemplate == commandHelpTemplate {
		if summary == "" {
			// Later sentences in the opening paragraph can qualify an action's
			// effects or preconditions. Keep them together on the overview.
			summary = commandParagraph(plainUsage)
		}
		return compactCommandHelp(command, invocation, path, summary, content, supplied, width)
	}
	if summary == "" {
		summary = commandSummary(plainUsage)
	}
	native, exampleRun := commandHelpInvocations(command, invocation)
	startup := path == "" && welcomeScreen(command)
	if path == "" {
		banner := ""
		if startup {
			banner = welcomeHeader(command)
		}
		if banner != "" {
			out.WriteString(strings.TrimSuffix(banner, "\n"))
		} else {
			out.WriteString(style.render(style.title, welcomeTitle))
			if version := welcomeVersion(command.Version); version != "" {
				separator := "  "
				if ansi.StringWidth(welcomeTitle+separator+version) > width {
					separator = "\n"
				}
				out.WriteString(separator + style.render(style.note, version))
			}
			out.WriteByte('\n')
		}
		out.WriteString(style.render(style.note, wrapDescription(usage, "", width)))
		if !startup {
			out.WriteString("\n" + heading("USAGE") + "\n")
			out.WriteString(style.synopsis(name, []string{"[GLOBAL FLAGS]", "COMMAND"}, width))
		}
	} else if fullReferenceRequested(command) {
		out.WriteString(heading("NAME") + "\n")
		writeCommandIdentity(&out, style.render(style.title, name), strings.TrimSuffix(summary, "."), width)
		out.WriteString("\n" + heading("SYNOPSIS") + "\n")
		out.WriteString(commandSynopsis(command, name, invocation, width))
	} else {
		out.WriteString(commandIntroduction(command, invocation, path, summary, width))
	}
	note := content.InputNote
	if note == "" {
		note = synopsisInputNote(command)
	}
	if note != "" {
		out.WriteByte('\n')
		out.WriteString(wrapDescription(note, "  ", width))
	}
	writePermissionNote(&out, command, width)
	if request.RequestFileFlag(command) != nil {
		out.WriteByte('\n')
		out.WriteString(wrapDescription(requestPipeNote, "  ", width))
		if example := requestPipeExample(native, path); example != "" {
			fmt.Fprintf(&out, "    $ %s\n", commandsuggest.Record(command, example))
		}
	}
	description := content.Description
	if strings.Join(strings.Fields(plainUsage), " ") != strings.Join(strings.Fields(summary), " ") {
		description = joinHelpDescriptions(usage, description)
	}
	if description = descriptionAfterSummary(terminalProse(description), summary); description != "" {
		out.WriteString("\n" + heading("DESCRIPTION") + "\n" + wrapPlainDescription(description, "  ", width))
	}
	showSearch := false
	if path == "" {
		content.Examples = []Example{{"Set up your API key:", "help setup"}}
		if explore := command.Command("explore"); explore != nil && !explore.Hidden {
			showSearch = true
			content.Examples = append(content.Examples, Example{"Find commands. Replace browse with a keyword:", "explore browse"})
		}
		if admin := command.Command("admin"); admin != nil && !admin.Hidden {
			content.Examples = append(content.Examples, Example{"Admin commands for keys and limits:", "admin"})
		}
		if !startup {
			if auth := command.Command("auth"); auth != nil && !auth.Hidden {
				if status := auth.Command("status"); status != nil && !status.Hidden {
					content.Examples = append(content.Examples, Example{"Check the selected organization and project:", "auth status"})
				}
			}
			content.Examples = append(content.Examples, Example{"List available models:", "models list"})
			if help := command.Command("help"); help != nil && help.Command("piping") != nil {
				content.Examples = append(content.Examples, Example{"Pipe text, files, and API requests:", "help piping"})
			}
		}
	}
	if len(content.Examples) > 0 && exampleRun != "" {
		run := exampleRun
		var names []string
		for _, child := range VisibleCommands(command) {
			names = append(names, child.Name)
		}
		for _, example := range content.Examples {
			names = append(names, run+" "+example.Command)
		}
		column := helpDescriptionColumn(navigationWidth, names)
		title := "EXAMPLES"
		if path == "" {
			title = "START HERE"
		}
		out.WriteString("\n" + heading(title) + "\n")
		for i, example := range content.Examples {
			if path == "" {
				if column == 0 && i > 0 {
					out.WriteByte('\n')
				}
				label := commandsuggest.Record(command, run+" "+example.Command)
				out.WriteString(style.entry(run+" "+example.Command, strings.TrimSuffix(example.Description, ":")+".", label, style.note, navigationWidth, column))
				continue
			}
			if i > 0 {
				out.WriteByte('\n')
			}
			out.WriteString(wrapDescription(example.Description, "  ", width))
			fmt.Fprintf(&out, "    $ %s\n", recordHelpExample(command, run+" "+example.Command, content.BashExamples))
		}
		if !supplied && (path == "files create" || path == "files upload") {
			out.WriteString(wrapDescription("example.txt is the path to your existing file. Replace it with your file's path.", "  ", width))
		}
	}
	if len(VisibleCommands(command)) > 0 {
		out.WriteByte('\n')
		out.WriteString(commandList(command, navigationWidth, navigationSuggestions(command, native, path)))
	}
	if flags := commandHelpFlags(command); len(flags) > 0 {
		title := "FLAGS"
		if path == "" {
			title = "GLOBAL FLAGS"
		}
		out.WriteString("\n" + heading(title) + "\n")
		out.WriteString(fullFlagGroups(command, flags, width))
	}
	full := fullReferenceRequested(command)
	if flags := command.VisiblePersistentFlags(); len(flags) > 0 {
		if full {
			out.WriteString("\n" + heading("GLOBAL FLAGS") + "\n")
		} else if content.GlobalOptionsNote != "" {
			out.WriteString("\n" + heading("OUTPUT") + "\n")
		}
		if full {
			out.WriteString(globalFlagIndex(command, flags, width))
			if content.GlobalOptionsNote != "" {
				out.WriteByte('\n')
			}
		}
		if content.GlobalOptionsNote != "" {
			out.WriteString(wrapDescription(content.GlobalOptionsNote, "  ", width))
		}
		if command.Root().Metadata["help-control-launcher"] == true {
			out.WriteString("\n" + wrapPlainDescription("For global flags, run the same executable with --help.", "", width))
		} else {
			globalHelp := commandsuggest.Record(command, native+" --help")
			if full {
				fmt.Fprintf(&out, "\n  Run $ %s for details.\n", globalHelp)
			} else {
				fmt.Fprintf(&out, "\n%s %s\n", style.render(style.note, "Global flags:"), globalHelp)
			}
		}
	}
	hasChildren := native != "" && (path == "" || full) && len(VisibleCommands(command)) > 0
	showKeySetup := native != "" && path != "" && full && content.InheritedFlagHelp == nil && content.Notes == ""
	if hasChildren || path == "" || showKeySetup || content.Notes != "" {
		out.WriteString("\n" + heading("NOTES") + "\n")
	}
	if hasChildren {
		name := strings.TrimSpace(native + " " + path)
		if ansi.StringWidth("  Command help: "+name+" COMMAND --help") <= width {
			fmt.Fprintf(&out, "  Command help: %s COMMAND --help\n", name)
		} else {
			out.WriteString("  Command help:\n" + style.synopsis(name, []string{"COMMAND", "--help"}, width))
		}
	}
	if showSearch && native != "" {
		const label = "Interactive search:"
		search := native + " explore"
		if ansi.StringWidth("  "+label+" "+search) <= width {
			fmt.Fprintf(&out, "  %s %s\n", label, commandsuggest.Record(command, search))
		} else {
			out.WriteString(wrapDescription(label, "  ", width))
			fmt.Fprintf(&out, "    %s\n", commandsuggest.Record(command, search))
		}
	}
	if content.Notes != "" {
		out.WriteString(style.render(style.note, wrapDescription(content.Notes, "  ", width)))
	} else if path == "" {
		out.WriteString(style.render(style.note, wrapDescription("Help needs no API key or internet.", "  ", width)))
	} else if showKeySetup {
		topic := "help setup"
		if topicFor, ok := command.Root().Metadata["help-key-setup-topic"].(func(*cli.Command) string); ok {
			topic = topicFor(command)
		}
		fmt.Fprintf(&out, "  Key setup: %s\n", commandsuggest.Record(command, native+" "+topic))
	}
	output := command.Root().Writer
	if output == nil {
		output = os.Stdout
	}
	if welcomeTerminal(output) {
		out.WriteByte('\n')
	}
	return out.String()
}

// Keep the first page useful on a terminal. The full reference owns secondary
// examples, generated API prose, and the complete list of flags.
func compactCommandHelp(command *cli.Command, invocation, path, summary string, content Content, supplied bool, width int) string {
	var out strings.Builder
	style := commandHelpStyle(command)
	out.WriteString(commandIntroduction(command, invocation, path, summary, width))

	// Custom input notes can describe conditional requirements and forms.
	var inputNote string
	if content.InputNote == "" {
		if remaining := remainingInputs(command); len(remaining) != 0 {
			names, keys, flagNote := inputLabels(command, remaining)
			out.WriteByte('\n')
			out.WriteString(wrapPlainDescription("Still needed: "+names, "  ", width))
			out.WriteString(wrapDescription(keys, "  ", width))
			out.WriteString(wrapDescription(flagNote, "  ", width))
		} else {
			inputNote = synopsisInputNote(command)
		}
	}

	native, exampleRun := commandHelpInvocations(command, invocation)
	var example string
	exampleTitle := "EXAMPLE"
	if len(content.Examples) != 0 && exampleRun != "" {
		example = exampleRun + " " + content.Examples[0].Command
		if content.BashExamples {
			exampleTitle = "EXAMPLE (BASH OR ZSH)"
		}
	} else {
		example = requestPipeExample(native, path)
	}
	if example != "" {
		out.WriteString("\n" + style.render(style.section, exampleTitle) + "\n")
		fmt.Fprintf(&out, "  $ %s\n", recordHelpExample(command, example, content.BashExamples))
	}
	if inputNote != "" {
		out.WriteByte('\n')
		out.WriteString(wrapDescription(inputNote, "  ", width))
	}
	// Handwritten guidance can describe saving, interactive inputs or other
	// operational constraints that users need before running the example.
	if !supplied && content.Description != "" {
		if note := commandSummary(descriptionAfterSummary(terminalProse(content.Description), summary)); note != "" {
			out.WriteByte('\n')
			out.WriteString(wrapPlainDescription(note, "  ", width))
		}
	}
	if supplied {
		notes := terminalProse(content.CompactNote)
		if notes == "" {
			notes = joinHelpDescriptions(terminalProse(content.InputNote), descriptionAfterSummary(terminalProse(content.Description), summary))
		}
		for _, text := range []string{notes, terminalProse(content.GlobalOptionsNote), terminalProse(content.Notes)} {
			if text != "" {
				out.WriteByte('\n')
				out.WriteString(wrapPlainDescription(text, "  ", width))
			}
		}
	}
	writePermissionNote(&out, command, width)
	if request.RequestFileFlag(command) != nil {
		out.WriteByte('\n')
		out.WriteString(wrapDescription(requestPipeNote, "  ", width))
		if declaredFlag(command, "dry-run") != nil {
			out.WriteByte('\n')
			out.WriteString(wrapDescription("Add --dry-run to preview the redacted request without contacting the API.", "  ", width))
		}
	}
	referenceTitle := "FULL REFERENCE"
	rows, filters, complete := compactFlagRows(command, example, width, content.SearchFilters)
	if rows != "" {
		section := "FLAGS"
		if !complete {
			section, referenceTitle = "COMMON FLAGS", "ALL FLAGS"
		}
		out.WriteString("\n" + style.render(style.section, section) + "\n" + rows)
	}
	if filters != "" {
		out.WriteString("\n" + style.render(style.section, "SEARCH FILTERS") + "\n" + filters)
	}
	// If the overview already contains the command's entire local guidance,
	// there is no additional reference for its user to discover.
	if rows == "" && filters == "" && len(content.Examples) <= 1 && content.CompactNote == "" &&
		command.Metadata["help-command-section"] != "Retired commands" &&
		descriptionAfterSummary(terminalProse(command.Usage), summary) == "" &&
		(supplied || strings.TrimSpace(command.Description) == "") {
		return out.String()
	}
	out.WriteString("\n" + style.render(style.note, referenceTitle) + "\n")
	if reference := fullReferenceCommand(command, invocation, path); reference != "" {
		fmt.Fprintf(&out, "  %s\n", commandsuggest.Record(command, reference))
	} else {
		out.WriteString(wrapPlainDescription("Use the same executable with help --all "+path+".", "  ", width))
	}
	return out.String()
}

func commandIntroduction(command *cli.Command, invocation, path, summary string, width int) string {
	if display, _ := command.Root().Metadata["help-display-invocation"].(string); display != "" {
		invocation = display
	}
	name := strings.TrimSpace(invocation + " " + path)
	if command.Metadata["help-command-section"] == "Retired commands" {
		style := commandHelpStyle(command)
		return style.render(style.title, name) + "\n" + wrapPlainDescription(summary, "  ", width)
	}
	return strings.TrimPrefix(commandSynopsis(command, name, invocation, width), "  ") + wrapPlainDescription(summary, "  ", width)
}

func writeCommandIdentity(out *strings.Builder, name, summary string, width int) {
	out.WriteString("  " + name)
	if summary == "" {
		out.WriteByte('\n')
		return
	}
	out.WriteString(" -")
	column := 4 + ansi.StringWidth(name)
	for _, word := range strings.Fields(summary) {
		if column+1+ansi.StringWidth(word) > width {
			out.WriteString("\n  ")
			column = 2
		} else {
			out.WriteByte(' ')
			column++
		}
		out.WriteString(word)
		column += ansi.StringWidth(word)
	}
	out.WriteByte('\n')
}

func commandParagraph(usage string) string {
	paragraph, _, _ := strings.Cut(usage, "\n\n")
	// The complete description retains references. Summaries name the operation
	// without allowing documentation URLs to overwhelm command indexes.
	for start := 0; start < len(paragraph); {
		index := strings.Index(paragraph[start:], " (http")
		if index < 0 {
			break
		}
		index += start
		end := inlineClosing(paragraph, index+1, '(', ')')
		if end < 0 {
			break
		}
		reference := paragraph[index+2 : end]
		if (strings.HasPrefix(reference, "https://") || strings.HasPrefix(reference, "http://")) && !strings.ContainsAny(reference, " \t\n") {
			paragraph = paragraph[:index] + paragraph[end+1:]
			start = index
		} else {
			start = end + 1
		}
	}
	// A trailing "Learn more" link belongs in the reference with its URL.
	return strings.TrimSuffix(strings.Join(strings.Fields(paragraph), " "), " Learn more.")
}

func commandSummary(usage string) string {
	paragraph := commandParagraph(usage)
	for i := range len(paragraph) - 1 {
		if strings.ContainsRune(".!?", rune(paragraph[i])) && paragraph[i+1] == ' ' {
			if strings.HasSuffix(paragraph[:i+1], "i.e.") || strings.HasSuffix(paragraph[:i+1], "e.g.") {
				continue
			}
			return paragraph[:i+1]
		}
	}
	return paragraph
}

func joinHelpDescriptions(descriptions ...string) string {
	var paragraphs []string
	seen := map[string]bool{}
	for _, description := range descriptions {
		for _, paragraph := range strings.Split(description, "\n\n") {
			key := strings.Join(strings.Fields(paragraph), " ")
			if key != "" && !seen[key] {
				paragraphs = append(paragraphs, paragraph)
				seen[key] = true
			}
		}
	}
	return strings.Join(paragraphs, "\n\n")
}

// Remove the sentence already shown in NAME. Keep references and any details
// attached to that sentence when the complete text differs from the summary.
func descriptionAfterSummary(description, summary string) string {
	if summary == "" {
		return description
	}
	first, rest, _ := strings.Cut(description, "\n")
	if strings.TrimSuffix(first, ".") == strings.TrimSuffix(summary, ".") {
		return strings.TrimLeft(rest, "\n")
	}
	if !strings.HasSuffix(summary, ".") && !strings.HasSuffix(summary, "?") && !strings.HasSuffix(summary, "!") {
		summary += "."
	}
	return strings.TrimPrefix(description, summary+" ")
}

func globalFlagIndex(command *cli.Command, flags []cli.Flag, width int) string {
	// Full help accounts for every inherited spelling, including flags the
	// command rejects. Only the overview and completion omit those flags.
	var names, unsupported []string
	seen := map[string]bool{}
	for _, flag := range flags {
		supported := SuggestFlag(command, flag)
		for _, name := range flag.Names() {
			if name == "" || seen[name] {
				continue
			}
			seen[name] = true
			prefix := "--"
			if len(name) == 1 {
				prefix = "-"
			}
			if supported {
				names = append(names, prefix+name)
			} else {
				unsupported = append(unsupported, prefix+name)
			}
		}
	}
	index := wrapPlainDescription(strings.Join(names, ", "), "  ", width)
	if len(unsupported) == 0 {
		return index
	}
	var out strings.Builder
	out.WriteString(index)
	if index != "" {
		out.WriteByte('\n')
	}
	style := commandHelpStyle(command)
	out.WriteString(style.render(style.section, wrapPlainDescription("Unsupported for this command", "  ", width)))
	writeFlagLabels(&out, unsupported, "    ", width)
	return out.String()
}

var examples = map[string][]Example{
	"org": {
		{"List projects", "admin org projects list"},
		{"Show API spending by project for last month (UTC)", "org costs report --period last-month"},
		{"Show API usage by project for last month (UTC)", "org usage report --period last-month"},
		{"Compare spending by project", "org costs report --since 30d --compare previous"},
		{"Check project access, keys, and spend alerts", "org audit --health"},
		{"Audit stale project API keys (replace the example UTC cutoff)", "org audit --unused-before 2026-09-01"},
	},
	"org projects": {
		{"List projects", "admin org projects list"},
		{"Check available creation options", "admin org projects create --help"},
		{"Preview setup with a tool disabled", "org projects bootstrap --name Reports --disable-tool mcp --dry-run"},
	},
	"org keys": {
		{"List keys by project name", "org keys list --project Reports"},
		{"See how to preview stale keys", "org keys cleanup --help"},
	},
	"org usage": {
		{"Show API usage by model for last month (UTC)", "org usage report --period last-month --group-by model"},
		{"Show API usage by user for last month (UTC)", "org usage report --period last-month --group-by user"},
	},
	"admin": {
		{"Show the active organization and project:", "auth status"},
		{"Find workflows for access, keys, health, and spending:", "org --help"},
		{"Preview project limits and permissions:", "projects setup --help"},
	},
	"images": {{"Generate an image:", `images generate --prompt "A tiny orange robot"`}},
	"models list": {
		{"List available models:", "models list"},
		{"Return complete JSON:", "models list --format json"},
		{"Print model IDs for a script:", "models list --transform id --raw-output"},
	},
	"models retrieve": {{"Inspect a model:", "models retrieve --model gpt-5.5"}},
	"responses create": {
		{"Create a text response:", `responses create --input "Say hello"`},
		{"Extract structured data with a request file containing a JSON schema:", "responses create --request-file extract.json --answer-only"},
	},
	"files create":      {{"Upload an existing file:", `files create --file ./example.txt --purpose assistants`}},
	"files upload":      {{"Upload an existing file:", `files upload --file ./example.txt --purpose assistants`}},
	"skills create":     {{"Upload a skill from a folder containing SKILL.md:", "skills create --files ./demo-skill"}},
	"images generate":   {{"Generate an image:", `images generate --prompt "A tiny orange robot"`}},
	"images inline":     {{"Turn automatic image previews on:", "images inline on"}},
	"images inline on":  {{"Turn automatic image previews on:", "images inline on"}},
	"images inline off": {{"Turn automatic image previews off:", "images inline off"}},

	"embeddings create":          {{"Embed two texts:", `embeddings create --model text-embedding-3-small --input-structured "[hi, bye]"`}},
	"moderations create":         {{"Check two texts:", `moderations create --input-structured "[hi, bye]"`}},
	"conversations create":       {{"Start with a user message:", `conversations create --item "{role: user, content: Hi}"`}},
	"conversations items create": {{"Add a user message:", `conversations items create conv_1 --item "{role: user, content: Hi}"`}},
	"uploads complete":           {{"Supply part IDs in file order:", "uploads complete upload_abc123 --part-id part_a --part-id part_b"}},
	"vector-stores files create": {{"Attach an uploaded file:", "vector-stores files create vs_abc123 --file-id file-abc123"}},
	"vector-stores search":       {{"Search for two terms:", `vector-stores search vs_abc123 --query-structured "[fees, taxes]"`}},
}

func isRequired(flag cli.Flag) bool {
	if required, ok := flag.(interface{ IsRequiredAsFlagOrStdin() bool }); ok {
		return required.IsRequiredAsFlagOrStdin()
	}
	required, ok := flag.(cli.RequiredFlag)
	return ok && required.IsRequired()
}

func shortDescription(text string) string {
	return commandSummary(terminalProse(text))
}
