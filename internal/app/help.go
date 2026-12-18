package app

import (
	"fmt"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	imagecommands "github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/commands/manpages"
	"github.com/openai/openai-cli/internal/modeldefaults"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// ConfigureHelp decorates help without changing API commands or their defaults.
func ConfigureHelp(root *cli.Command, args []string) ([]string, bool, error) {
	localcommands.OrderImages(root)
	configureGlobalFlagDescriptions(root)
	configureHelpGroups(root)
	root.Metadata["help-key-setup-topic"] = func(command *cli.Command) string {
		// Cloned org actions retain their credential requirement even without an admin ancestor.
		return keySetupTopic(command.Metadata[admin.CredentialsRequiredMetadata] == true || isAdminAPICommand(command))
	}
	manpages.ConfigureHelp(root)
	configureImageHelpContent(root)
	configureLocalHelpContent(root)
	configureBatchHelpContent(root)
	args, handled, err := clihelp.Configure(root, args)
	admin.ConfigureSetupHelp(root)
	return args, handled, err
}

// Apply copy to root-owned flags only. A request field with the same name keeps
// its generated description, sources, defaults, and parser behavior.
func configureGlobalFlagDescriptions(root *cli.Command) {
	for _, flag := range root.Flags {
		// Root flags can retain their request flag behind a persistent wrapper.
		if wrapped, ok := flag.(interface {
			RequestFlag() *requestflag.Flag[string]
		}); ok {
			flag = wrapped.RequestFlag()
		}
		if wrapped, ok := flag.(interface{ CLIStringFlag() *cli.StringFlag }); ok {
			flag = wrapped.CLIStringFlag()
		}
		switch flag := flag.(type) {
		case *requestflag.Flag[string]:
			switch flag.Name {
			case "api-key":
				flag.Usage = "Authenticate API requests. Set OPENAI_API_KEY to keep the key out of shell history."
			case "admin-api-key":
				flag.Usage = "Authenticate organization administration requests. Set OPENAI_ADMIN_KEY; a project API key cannot replace an admin key."
			case "organization":
				flag.Usage = "Organization ID to send in the OpenAI-Organization request header."
			case "project":
				flag.Usage = "Project ID to send in the OpenAI-Project request header."
			case "webhook-secret":
				flag.Usage = "Webhook signing secret passed to the SDK. The CLI has no webhook verification command."
			default:
				continue
			}
			// Environment names remain visible, but configured values never appear.
			flag.HideDefault = true
		case *cli.StringFlag:
			switch flag.Name {
			case "base-url":
				flag.Usage = "Send API requests to this endpoint. HTTPS is required except for localhost or loopback IP addresses.\nEnv: OPENAI_BASE_URL"
				flag.DefaultText = "https://api.openai.com/v1"
			case "format":
				flag.Usage = "Choose how results are displayed. Format names are case-insensitive.\n" +
					"- auto: readable text, including pipes; --transform or --raw-output selects JSON handling.\n" +
					"- text: readable summary.\n" +
					"- json: full JSON.\n" +
					"- jsonl: one JSON value per line.\n" +
					"- yaml: YAML.\n" +
					"- explore: interactive JSON viewer (JSON when piped).\n" +
					"- pretty: styled JSON.\n" +
					"- raw: unformatted JSON.\n\n" +
					"For paginated lists, raw returns one API page envelope. It differs from --raw-output."
			case "format-error":
				flag.Usage = "Choose how errors are displayed on stderr. Uses the same formats as --format.\n" +
					"Defaults to readable text. Inherits json, jsonl, raw, or yaml from --format unless explicitly set.\n" +
					"Use json for full API error details. With auto, --transform-error selects JSON handling."
			case "transform":
				flag.Usage = "Show part of a JSON result, such as 'id', using GJSON path syntax.\n" +
					"For paginated lists, the path applies to each item, except in the interactive explore viewer.\n" +
					"With --format raw, the path applies to the page.\n" +
					"If the path does not match, keep the original result."
			case "transform-error":
				flag.Usage = "Show part of a JSON error, such as 'message', using GJSON path syntax.\n" +
					"API and local errors use 'message'; streamed errors can use 'error.message'.\n" +
					"If the path does not match, keep the original error."
			case requestconfig.MTLSClientCertFileFlag:
				flag.Usage = "PEM client certificate file for mutual TLS (mTLS). Use with --mtls-client-key-file.\n" +
					"Requires an explicit HTTPS endpoint through --base-url or OPENAI_BASE_URL.\n" +
					"For certificate chains, put the client certificate first, then intermediates."
				flag.HideDefault = true
			case requestconfig.MTLSClientKeyFileFlag:
				flag.Usage = "PEM private key file matching the mTLS client certificate. Use with --mtls-client-cert-file."
				flag.HideDefault = true
			}
		case *cli.BoolFlag:
			switch flag.Name {
			case "raw-output":
				flag.Usage = "Print string results without JSON quotes. Useful with --transform. Does not change error output."
			case "debug":
				flag.Usage = "Log redacted HTTP headers and per-attempt timing to stderr.\n" +
					"Use --debug-body or --debug-sse for bounded, redacted payload inspection. Review logs before sharing."
			}
		case *requestconfig.HeaderFlag:
			flag.Usage = "Add an HTTP request header as 'Name: Value'.\n" +
				"Repeat for multiple headers; the last value for each header name wins.\n" +
				"Example: -H 'X-Request-Tag: cli-test'.\n" +
				"Env: OPENAI_CUSTOM_HEADERS\n" +
				"Environment headers use one 'Name: Value' header per line. Flags override matching environment headers."
		}
	}
}

func configureImageHelpContent(root *cli.Command) {
	images := root.Command("images")
	if images == nil {
		return
	}
	const editInputs = "Supply a prompt. Choose --image for local files or --reference for a file ID, HTTPS URL, or JSON reference. " +
		"Piped JSON/YAML accepts image for local files or images for references."
	const formats = "This local command supports --format auto or text only."
	const selection = "It cannot use --transform or --raw-output."
	const localOutput = formats + "\n" + selection
	localFlags := map[string]string{
		"format": formats, "transform": selection, "raw-output": selection,
		"format-error": "", "transform-error": "",
	}
	for name, content := range map[string]clihelp.Content{
		"generate": {
			CompactNote: "Run without flags to open the image picker. You can also supply --prompt or pipe JSON/YAML. Images save to ~/Downloads/gpt-images/. " +
				"For API data without saving, use --format json without --name or --output-dir.",
			InputNote: "Supply the prompt with --prompt or piped JSON/YAML (key: prompt).\n" +
				"Run without flags to enter it in the interactive picker.",
			Description: "Run without flags to choose settings in an interactive terminal.\n" +
				"After saving, the picker reopens with your settings. Ctrl+C exits.\n\n" +
				"Saves to ~/Downloads/gpt-images/. Use --output-dir to choose an existing folder.\n" +
				"For API data without saving, use --format json without --name or --output-dir.\n" +
				"Size and quality choices depend on the model.",
			Examples: []clihelp.Example{{Description: "Generate and save an image:", Command: `images generate --prompt "A tiny cat" --name cat`}},
		},
		"edit": {
			InputNote: editInputs,
			CompactNote: "Edits save to ~/Downloads/gpt-images/ and preserve your source image. " +
				"For API data without saving, use --format json without --name or --output-dir.\n\n" + editInputs,
			Description: "Replace photo.png with your image's path and the prompt with your changes.\n" +
				"Keeps your original. Saves to ~/Downloads/gpt-images/.\n" +
				"Use --output-dir to choose an existing folder.\n" +
				"For API data without saving, use --format json without --name or --output-dir.\n" +
				"Size and quality choices depend on the model.",
			Examples: []clihelp.Example{
				{Description: "Edit and save an image:", Command: `images edit --image "photo.png" --prompt "Make the sky purple" --name purple-sky`},
				{Description: "Edit an uploaded image:", Command: `images edit --reference file-demo --prompt "Make the sky purple"`},
			},
		},
		"create-variation": {
			InputNote:   "Use images edit to create a new variation.",
			CompactNote: "Use images edit with a GPT Image model instead. Edits save to ~/Downloads/gpt-images/.",
			Description: "This endpoint is retired and no longer available. Use images edit with a GPT Image model and a prompt.\n" +
				"Replace photo.png with your image's path. Edits save to ~/Downloads/gpt-images/.\n" +
				"The options below describe the legacy variations contract.",
			Examples: []clihelp.Example{{Description: "Create a variation with images edit:", Command: `images edit --image "photo.png" --prompt "Create a variation of this image" --name variation`}},
		},
		"history": {
			Description: "List saved generations and edits for the current connection and project. " +
				"Private local history keeps result metadata for 30 days. Use latest for the newest result, or use a full ID. Clearing history keeps the original files.",
			Examples: []clihelp.Example{{Description: "List saved image results:", Command: "images history"}},
		},
		"preview": {
			CompactNote: "Preview a local PNG, JPEG, or WebP in a supported terminal. The preview limit is 64 MiB and 16 megapixels.",
			Description: imagecommands.PreviewDetails + "\nReplace photo.png with your saved image's path.\n" +
				"Pipes, CI and terminals without supported graphics or color cannot display previews.\n" +
				"Preview limits: 64 MiB and 16 megapixels. Larger originals are still kept.",
			Examples:          []clihelp.Example{{Description: "View a saved image:", Command: `images preview "photo.png"`}},
			GlobalOptionsNote: localOutput,
			InheritedFlagHelp: localFlags,
		},
		"models": {
			CompactNote: "Use --offline to skip API checks. Model visibility does not guarantee generation permissions or quota.",
			Description: "Shows exact model names and checks metadata visibility with your key.\n" +
				"Checks known image models individually, without loading the full API model list.\n" +
				"No images are generated. Checks stop after 15 seconds, with no retries.\n" +
				"Use --offline to show known names without an API key or access check.\n\n" +
				"The known list comes from this CLI's SDK; it may not include newly released models.\n" +
				"Visibility checks do not guarantee image-generation permissions or quota.\n" +
				"Readable output also works in scripts. Failed checks keep partial results and exit nonzero.",
			Examples: []clihelp.Example{
				{Description: "Check image model visibility:", Command: "images models"},
				{Description: "Use an exact model name:", Command: `images generate --prompt "A tiny orange robot" --model gpt-image-2.6-flare`},
				{Description: "Return JSON for scripts:", Command: "--format json images models"},
			},
		},
	} {
		if command := images.Command(name); command != nil {
			setCompleteHelpContent(command, content)
			if name == "generate" || name == "edit" {
				setBriefFlagDescriptions(command, map[string]string{
					"image":   "Source image to edit.",
					"prompt":  "Describe the image you want.",
					"name":    "Filename for the saved image.",
					"model":   "Image model to use.",
					"size":    "Image dimensions.",
					"quality": "Image quality.",
				})
			}
		}
	}
	if inline := images.Command("inline"); inline != nil {
		setCompleteHelpContent(inline, clihelp.Content{
			Description:       inline.Description,
			Examples:          []clihelp.Example{{Description: "Turn on automatic image previews:", Command: "images inline on"}},
			GlobalOptionsNote: localOutput,
			InheritedFlagHelp: localFlags,
		})
		for _, name := range []string{"on", "off"} {
			if command := inline.Command(name); command != nil {
				setCompleteHelpContent(command, clihelp.Content{
					Description:       command.Description,
					Examples:          []clihelp.Example{{Description: "Remember automatic image previews " + name + ":", Command: "images inline " + name}},
					GlobalOptionsNote: localOutput,
					InheritedFlagHelp: localFlags,
				})
			}
		}
	}
}

// Adapt only known feature pages. The shared renderer supplies flags and the
// current executable invocation without changing runtime command descriptions.
func setCompleteHelpContent(command *cli.Command, content clihelp.Content) {
	if command.Metadata == nil {
		command.Metadata = map[string]any{}
	}
	command.Metadata["help-content"] = content
	command.CustomHelpTemplate = ""
}

// Keep authored overviews alongside existing full guidance when help is configured again.
func setBriefFlagDescriptions(command *cli.Command, descriptions map[string]string) {
	existing, _ := command.Metadata["help-flag-usages"].([]clihelp.FlagUsage)
	usages := slices.Clone(existing)
	for _, flag := range command.Flags {
		names := flag.Names()
		if len(names) == 0 || descriptions[names[0]] == "" {
			continue
		}
		name := names[0]
		index := slices.IndexFunc(usages, func(entry clihelp.FlagUsage) bool {
			return entry.Owner == command && len(entry.Names) == 1 && entry.Names[0] == name
		})
		if index < 0 {
			usages = append(usages, clihelp.FlagUsage{Owner: command, Names: []string{name}, Brief: descriptions[name]})
		} else {
			usages[index].Brief = descriptions[name]
		}
	}
	command.Metadata["help-flag-usages"] = usages
}

// Known local utilities use the shared layout while retaining their authored
// descriptions, examples, and restrictions. Unrelated custom guides stay intact.
func configureLocalHelpContent(root *cli.Command) {
	const formats = "Local output supports --format auto, text, or json."
	const selection = "It does not support --transform or --raw-output."
	if doctor := root.Command("doctor"); doctor != nil {
		setCompleteHelpContent(doctor, clihelp.Content{
			CompactNote: "Doctor runs offline by default. Check that you trust the base URL before using --online.",
			Description: doctor.Description,
			Examples: []clihelp.Example{
				{Description: "Get the offline report as JSON.", Command: "doctor --format json"},
				{Description: "Check direct TCP access without sending credentials.", Command: "doctor --network"},
				{Description: "Test model listing with your API credential.", Command: "doctor --online"},
			},
		})
		doctor.Metadata["help-flag-usages"] = []clihelp.FlagUsage{
			{Owner: doctor, Names: []string{"network"},
				Brief: "Try a direct TCP connection to the API host and port. No HTTP, authentication, or service health checks."},
			{Owner: doctor, Names: []string{"online"},
				Brief: "Send GET /models to the configured base URL with your API credential. This tests only model listing."},
			{Owner: root, Names: []string{"debug"}, Usage: "Doctor suppresses HTTP debug logs to protect credentials and endpoint details."},
			{Owner: root, Names: []string{"format"}, Brief: "auto, text, or json (default: auto)",
				Usage: "Use --format auto, text, or json. Auto adapts to your terminal. Text always prints one line per check. " +
					"With --format json, errors use JSON on stderr unless you set --format-error."},
			{Owner: root, Names: []string{"format-error"}, Usage: "Choose the stderr format from " + strings.Join(OutputFormats, ", ") + ". " +
				"With --format json, errors use JSON unless you set --format-error."},
			{Owner: root, Names: []string{"transform", "raw-output"}, Usage: "Doctor does not support --transform or --raw-output.", Unsupported: true},
		}
	}
	localFlags := map[string]string{
		"format": formats, "transform": selection, "raw-output": selection,
		"format-error": "", "transform-error": "",
	}
	for _, path := range [][]string{{"codex"}, {"tokenizer"}, {"tokenizer", "view"}, {"tokenizer", "count"}, {"tokenizer", "inspect"}, {"tokenizer", "encodings"}, {"tokenizer", "licenses"}} {
		command := root
		for _, name := range path {
			command = command.Command(name)
			if command == nil {
				break
			}
		}
		if command == nil {
			continue
		}
		content := clihelp.Content{
			Description:       command.Description,
			GlobalOptionsNote: formats + " " + selection,
			InheritedFlagHelp: localFlags,
			Notes:             "This command runs locally. No API key or internet is required.",
		}
		switch strings.Join(path, " ") {
		case "codex":
			content.Examples = []clihelp.Example{{Description: "Show the Codex configuration guide URL:", Command: "codex --destination config"}}
		case "tokenizer":
			command.Metadata["help-optional-command"] = true
			const editorFormat = "The editor supports --format auto or text. For JSON, use tokenizer count or inspect."
			const editorSelection = "--transform and --raw-output are unsupported."
			content.GlobalOptionsNote = editorFormat + " " + editorSelection
			content.InheritedFlagHelp = map[string]string{
				"format": editorFormat, "transform": editorSelection, "raw-output": editorSelection,
				"format-error": "", "transform-error": "",
			}
			content.Description = "Opens the live editor in a terminal. Pipe text into tokenizer view to explore it. Use count or inspect for scripts.\n\n" + content.Description
			content.Examples = []clihelp.Example{
				{Description: "Open the live tokenizer editor:", Command: "tokenizer"},
				{Description: "Count tokens in text:", Command: `tokenizer count --text "hello world"`},
				{Description: "See piping examples:", Command: "help piping"},
			}
		case "tokenizer view":
			const editorFormat = "The editor requires --format auto and an interactive terminal. Use tokenizer count or inspect for script output."
			content.GlobalOptionsNote = editorFormat
			content.InheritedFlagHelp = map[string]string{
				"format": editorFormat, "transform": selection, "raw-output": selection,
				"format-error": "", "transform-error": "",
			}
			content.BashExamples = true
			content.Examples = []clihelp.Example{{Description: "Explore a UTF-8 file in Bash or zsh", Command: "tokenizer view < draft.txt"}}
		case "tokenizer count", "tokenizer inspect":
			content.CompactNote = "Supply UTF-8 with --text, --file, or stdin. Input is limited to 1 MiB. Ctrl+C stops long inputs."
			content.Examples = []clihelp.Example{{Description: "Tokenize literal text:", Command: strings.Join(path, " ") + ` --text 'Hello, world!'`}}
			if command.Name == "count" {
				const countFormat = "Count supports --format auto, text, or json."
				const transform = "Use --transform to select token_count, input_bytes, or encoding."
				const raw = "Use --raw-output for unquoted strings."
				content.GlobalOptionsNote = countFormat + " " + transform + " " + raw
				content.InheritedFlagHelp = map[string]string{
					"format": countFormat, "transform": transform, "raw-output": raw,
					"format-error": "", "transform-error": "",
				}
				content.Examples = append(content.Examples, clihelp.Example{Description: "Print only the token count:", Command: `tokenizer count -n --text 'Hello, world!'`})
			}
			labels, _ := command.Metadata["help-flag-labels"].([]clihelp.FlagLabel)
			command.Metadata["help-flag-labels"] = append(labels, clihelp.FlagLabel{Owner: command, Names: []string{"encoding"}, Label: "ENCODING"})
		}
		delete(command.Metadata, "local-help-full")
		setCompleteHelpContent(command, content)
	}
}

// Keep the API's bounds and defaults alongside the distinction between request and output limits.
func describePaginationFlags(command *cli.Command) {
	for _, flag := range command.Flags {
		maxItems, ok := flag.(*requestflag.Flag[int64])
		if ok && maxItems.Name == "max-items" && maxItems.Usage == "The maximum number of items to return (use -1 for unlimited)." {
			// Generated handlers distinguish omission from an explicit zero.
			maxItems.DefaultText = "unlimited"
			maxItems.Usage = "Maximum items to return; omit or use -1 for unlimited, or use 0 for no items."
		}
	}
	if command.Metadata[listPagerMetadata] != true {
		return
	}
	flags := pageFlags(command)
	var usage, defaultText *string
	var initial int64
	switch size := flags.size.(type) {
	case *requestflag.Flag[int64]:
		usage, defaultText, initial = &size.Usage, &size.DefaultText, size.Default
	case *requestflag.Flag[*int64]:
		usage, defaultText = &size.Usage, &size.DefaultText
		if size.Default != nil {
			initial = *size.Default
		}
	default:
		return
	}
	pageHelp := "Items per API page (one terminal screen when browsing)."
	if flags.hasCap {
		pageHelp = "Items per API page (one terminal screen when browsing, use --max-items to limit the total)."
	}
	if !strings.HasPrefix(*usage, pageHelp) {
		*usage = strings.TrimSpace(pageHelp + " " + *usage)
		*defaultText = "one terminal screen when browsing, otherwise the API default"
		if initial > 0 {
			*defaultText = fmt.Sprintf("one terminal screen when browsing, %d otherwise", initial)
		}
	}
}

func configureHelpGroups(root *cli.Command) {
	batchCommands := root.Command("batches")
	responses := root.Command("responses")
	if videos := root.Command("videos"); videos != nil {
		if list := videos.Command("list"); list != nil {
			list.Usage = "List project videos (legacy endpoint). " + legacyVideosRetirementNotice
		}
	}
	if models := root.Command("models"); models != nil {
		if list := models.Command("list"); list != nil {
			setCompleteHelpContent(list, clihelp.Content{
				Description: list.Description,
				Examples:    clihelp.CommandExamples(list, "models list"),
				CompactNote: "In the pager, Space moves forward, b moves back, and q quits. Filtering and sorting do not support --format raw. Use --format json for complete model records.",
			})
			setBriefFlagDescriptions(list, map[string]string{
				"filter":    "Match model IDs with id=VALUE or id~REGEX.",
				"sort-by":   "Sort model IDs ascending (id) or descending (~id).",
				"max-items": "Maximum models to return.",
			})
		}
	}
	groups := []clihelp.FlagGroup{
		{Title: "Authentication", Names: []string{"api-key", "admin-api-key", "webhook-secret", "mtls-client-cert-file", "mtls-client-key-file"}, Owner: root},
		{Title: "Output", Names: []string{"format", "format-error", "transform", "transform-error", "raw-output", "quiet", "verbose"}, Owner: root},
		{Title: "Request options", Names: []string{"organization", "project", "profile", "base-url", "header"}, Owner: root},
		{Title: "Troubleshooting", Names: []string{"debug", debugBodyFlag, debugSSEFlag, debugEventTimingFlag, debugMaxBytesFlag, debugMaxEventsFlag}, Owner: root},
	}
	labels := []clihelp.FlagLabel{
		{Owner: root, Names: []string{"api-key", "admin-api-key"}, Label: "KEY"},
		{Owner: root, Names: []string{"organization", "project"}, Label: "ID"},
		{Owner: root, Names: []string{"profile"}, Label: "NAME"},
		{Owner: root, Names: []string{"webhook-secret"}, Label: "SECRET"},
		{Owner: root, Names: []string{"header"}, Label: "'NAME: VALUE'"},
		{Owner: root, Names: []string{debugMaxBytesFlag}, Label: "BYTES"},
		{Owner: root, Names: []string{debugMaxEventsFlag}, Label: "COUNT"},
	}
	if group := root.Command("chat:completions"); group != nil {
		// List and export share the same metadata query flag on both routes.
		labels = append(labels, clihelp.FlagLabel{Owner: group.Command("list"), Names: []string{"metadata"}, Label: "JSON"})
	}
	// These definitions are shared within this command tree. Clip spare
	// capacity so later appends by tokenizer and manpages stay command-local.
	labels = slices.Clip(labels)
	images := root.Command("images")
	imageGroups := slices.Clip(append([]clihelp.FlagGroup{
		{Title: "Image settings", Names: []string{"model", "n", "size", "quality", "background", "moderation", "input-fidelity", "mask"}},
		{Title: "Image file format", Names: []string{"output-format", "output-compression"}},
		{Title: "Saving", Names: []string{"output-dir", "name"}},
		{Title: "Terminal previews", Names: []string{"inline"}},
		{Title: "Progress", Names: []string{"stream", "partial-images", "max-items"}},
		{Title: "API response", Names: []string{"response-format"}},
	}, groups...))
	imageLabels := []struct{ name, value string }{
		{"size", "SIZE"}, {"quality", "QUALITY"}, {"background", "BACKGROUND"},
		{"moderation", "LEVEL"}, {"input-fidelity", "FIDELITY"},
		{"output-format", "FORMAT"}, {"response-format", "FORMAT"},
		{"name", "NAME"}, {"inline", "MODE"},
	}
	var visit func(*cli.Command, bool)
	visit = func(command *cli.Command, image bool) {
		if command.Metadata == nil {
			command.Metadata = map[string]any{}
		}
		resource := localcommands.ResourceName(command)
		if resource == "" {
			resource = command.Name
		}
		switch resource {
		case "admin:organization:usage":
			if command.Command("report") != nil {
				setCompleteHelpContent(command, clihelp.Content{
					Description: command.Description,
					Examples: []clihelp.Example{{
						Description: "Completions by project for seven complete UTC days (Admin API key):",
						Command:     "admin usage report --since 7d --activity completions",
					}},
				})
			}
		case "admin:organization:external-storage":
			if validate := command.Command("validate"); validate != nil {
				setCompleteHelpContent(validate, clihelp.Content{
					Summary: "Checks access by writing test files to your cloud storage. Success enables Private Safety Processing with the project's existing retention policy.",
				})
			}
		case "skills", "skills:versions":
			if create := command.Command("create"); create != nil {
				for _, flag := range create.Flags {
					if files, ok := flag.(*requestflag.Flag[[]string]); ok && files.Name == "files" {
						files.Usage = "Pass a folder (including hidden files), a ZIP path, or - for ZIP bytes from stdin. Remove symbolic links and special files before uploading a folder."
					}
				}
			}
		case "responses", "beta:responses":
			const savedImagesNote = "Use --image-output-dir DIRECTORY to save completed image tool results."
			if retrieve := command.Command("retrieve"); resource == "responses" && retrieve != nil {
				setCompleteHelpContent(retrieve, clihelp.Content{Summary: retrieve.Usage, Description: retrieve.Description, CompactNote: savedImagesNote})
			}
			if create := command.Command("create"); create != nil {
				path := strings.ReplaceAll(resource, ":", " ") + " create"
				content := clihelp.Content{
					Summary:     "Creates a model response.",
					Description: create.Description,
					Examples:    clihelp.CommandExamples(create, path),
				}
				modelBrief := "Model ID to use."
				if resource == "responses" {
					content.CompactNote = "Use --answer-only to save just the answer text. " + savedImagesNote
					modelBrief = "Fresh requests with input default to " + modeldefaults.Responses + " on global, US, and EU OpenAI endpoints."
					for _, flag := range create.Flags {
						if model, ok := flag.(*requestflag.Flag[string]); ok && model.Name == "model" {
							model.Usage = "Model ID. " + modelBrief + " Use --model to choose another model."
							break
						}
					}
				}
				setCompleteHelpContent(create, content)
				setBriefFlagDescriptions(create, map[string]string{
					"model":             modelBrief,
					"input":             "Text, images, files, audio, or video references.",
					"instructions":      "System or developer instructions.",
					"stream":            "Stream the response as it is generated.",
					"max-output-tokens": "Output token limit, including reasoning tokens.",
				})
			}
		case "chat:completions":
			if create := command.Command("create"); create != nil {
				setCompleteHelpContent(create, clihelp.Content{
					Summary:     "Generate a chat completion from a conversation.",
					Description: create.Description,
					Examples: []clihelp.Example{{Description: "Send one message:",
						Command: `chat completions create --model gpt-6-luna --message '{role: user, content: Hi}'`}},
				})
				setBriefFlagDescriptions(create, map[string]string{
					"message":               "A message in the conversation.",
					"model":                 "Model ID to use.",
					"stream":                "Stream the reply as it is generated.",
					"max-completion-tokens": "Output token limit, including reasoning tokens.",
					"temperature":           "Sampling temperature, from 0 to 2.",
				})
			}
		}
		if responses != nil && (command == responses.Command("create") || command == responses.Command("compact")) {
			for _, flag := range command.Flags {
				if options, ok := flag.(*requestflag.Flag[map[string]any]); ok && options.Name == "image" {
					options.HideDefault = true
					options.Usage = `Pass --image '{"context_compression":"enabled"}' or set --image.context-compression to auto, enabled, or disabled.`
					break
				}
			}
		}
		if batchCommands != nil && (command == batchCommands.Command("create") || command == batchCommands.Command("submit")) {
			for _, flag := range command.Flags {
				if metadata, ok := flag.(*requestflag.Flag[map[string]any]); ok && metadata.Name == "metadata" {
					const example = "Use a JSON object, for example: --metadata '{\"scenario\":\"example\"}'.\n\n"
					if !strings.HasPrefix(metadata.Usage, example) {
						metadata.Usage = example + metadata.Usage
					}
				}
			}
		}
		positional, _ := command.Metadata["help-positional-flags"].([]string)
		extra := len(positional)
		sections := groups
		if image {
			sections = imageGroups
			extra += len(imageLabels)
		}
		command.Metadata["help-flag-groups"] = sections
		commandLabels := labels
		if extra > 0 {
			commandLabels = make([]clihelp.FlagLabel, len(labels), len(labels)+extra)
			copy(commandLabels, labels)
		}
		for _, name := range positional {
			commandLabels = append(commandLabels, clihelp.FlagLabel{
				Owner: command, Names: []string{name}, Label: strings.ToUpper(strings.ReplaceAll(name, "-", "_")),
			})
		}
		if image {
			for _, label := range imageLabels {
				commandLabels = append(commandLabels, clihelp.FlagLabel{Owner: command, Names: []string{label.name}, Label: label.value})
			}
		}
		command.Metadata["help-flag-labels"] = commandLabels
		describePaginationFlags(command)
		for _, child := range command.Commands {
			visit(child, image || child == images)
		}
	}
	visit(root, false)
}
