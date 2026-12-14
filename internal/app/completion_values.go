package app

import (
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/autocomplete"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/usage"
	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/openai/openai-cli/internal/tokenizer"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

// configureCompletionValues binds suggestions to flag identity, not a shared
// name or help prose. Suggestions never restrict accepted request values.
func configureCompletionValues(root *cli.Command) {
	values := make(map[cli.Flag][]autocomplete.ShellCompletion)
	bindChoices := func(command *cli.Command, name string, choices []autocomplete.ShellCompletion) {
		if command == nil {
			return
		}
		for _, flag := range command.Flags {
			if slices.Contains(flag.Names(), name) {
				values[flag] = slices.Clone(choices)
			}
		}
	}
	bind := func(command *cli.Command, name string, choices []string) {
		bindChoices(command, name, autocomplete.NewValueCompletions(choices))
	}
	bindPath := func(path, flag string, choices []string) {
		command := root
		for _, name := range strings.Fields(path) {
			command = command.Command(name)
			if command == nil {
				return
			}
		}
		bind(command, flag, choices)
	}
	bindPath("org keys rotation-plan", "owner", []string{"service-account", "admin", "user"})
	bindPath("admin org projects create", "geography", []string{"eu"})
	bindPath("org members invite", "role", []string{"member", "owner"})
	bindPath("org groups grant", "role", []string{"member", "owner"})
	bindPath("profile set", "unset", []string{"organization", "project", "base_url"})
	bindPath("org keys list", "owner-project-access", []string{"active", "inactive", "any"})
	bind(root, "format", OutputFormats)
	bind(root, "format-error", OutputFormats)
	// Bind the original API flags. Nested routes and task shortcuts share them.
	if projects := root.Command("admin:organization:projects"); projects != nil {
		setup := projects.Command("setup")
		bind(setup, "role", []string{"member", "owner"})
		bind(setup, "model-permission-mode", []string{"allow_list", "deny_list"})
		tools := []string{"code_interpreter", "file_search", "image_generation", "mcp", "web_search"}
		bind(setup, "enable-tool", tools)
		bind(setup, "disable-tool", tools)
		regions := []string{
			"GLOBAL", "US_STORAGE_PROCESSING", "EU_STORAGE_PROCESSING", "JP_STORAGE", "JP_STORAGE_PROCESSING",
			"KR_STORAGE", "CA_STORAGE", "SG_STORAGE", "IN_STORAGE", "IN_STORAGE_PROCESSING", "AU_STORAGE",
			"AU_STORAGE_PROCESSING", "GB_STORAGE", "AE_STORAGE", "AE_STORAGE_PROCESSING",
		}
		bind(setup, "residency", regions)
		bind(projects.Command("create"), "residency", regions)
	}
	if group := root.Command("admin:organization:usage"); group != nil {
		report := group.Command("report")
		bind(report, "group-by", []string{"project", "user", "api-key", "model"})
		bind(report, "export", []string{"csv"})
		bind(report, "activity", usage.ReportActivities())
	}
	bindCreate := func(resource, flag string, choices ...string) {
		if command := root.Command(resource); command != nil {
			bind(command.Command("create"), flag, choices)
		}
	}
	// Offer a short list of documented choices for each operation. The SDK
	// model types also include older IDs and IDs for other endpoints.
	textModels := []string{
		openai.ChatModelGPT6Luna,
		openai.ChatModelGPT6_1Terra,
		openai.ChatModelGPT6_2Astra,
		openai.ChatModelGPT6_2Sol,
	}
	bindCreate("responses", "model", textModels...)
	bindCreate("chat:completions", "model", textModels...)
	bindCreate("embeddings", "model", openai.EmbeddingModelTextEmbedding3Large, openai.EmbeddingModelTextEmbedding3Small)
	bindCreate("moderations", "model", openai.ModerationModelOmniModerationLatest)
	bindCreate("audio:transcriptions", "model", openai.AudioModelGPTTranscribe)
	bindCreate("audio:speech", "model", modeldefaults.Speech, openai.SpeechModelGPT4oMiniTTS)
	bindCreate("embeddings", "encoding-format",
		string(openai.EmbeddingNewParamsEncodingFormatFloat), string(openai.EmbeddingNewParamsEncodingFormatBase64))
	bindCreate("audio:speech", "response-format", audio.SpeechFormats()...)
	bindCreate("audio:speech", "stream-format",
		string(openai.AudioSpeechNewParamsStreamFormatSSE), string(openai.AudioSpeechNewParamsStreamFormatAudio))
	bindCreate("audio:transcriptions", "response-format",
		string(openai.AudioResponseFormatJSON), string(openai.AudioResponseFormatText),
		string(openai.AudioResponseFormatSRT), string(openai.AudioResponseFormatVerboseJSON),
		string(openai.AudioResponseFormatVTT), string(openai.AudioResponseFormatDiarizedJSON))
	bindCreate("audio:translations", "response-format",
		string(openai.AudioTranslationNewParamsResponseFormatJSON), string(openai.AudioTranslationNewParamsResponseFormatText),
		string(openai.AudioTranslationNewParamsResponseFormatSRT), string(openai.AudioTranslationNewParamsResponseFormatVerboseJSON),
		string(openai.AudioTranslationNewParamsResponseFormatVTT))
	// Local command format contracts are narrower than API output formats.
	formats := func(command *cli.Command, choices ...string) {
		if command == nil {
			return
		}
		if command.Metadata == nil {
			command.Metadata = map[string]any{}
		}
		overrides, _ := command.Metadata["completion-root-flag-values"].(map[string][]string)
		if overrides == nil {
			overrides = map[string][]string{}
		}
		overrides["format"] = choices
		command.Metadata["completion-root-flag-values"] = overrides
	}
	formats(root.Command("codex"), "auto", "text", "json")
	formats(root.Command("doctor"), "auto", "text", "json")
	if auth := root.Command("auth"); auth != nil {
		formats(auth.Command("status"), "auto", "text", "json")
	}
	if admin := root.Command("admin"); admin != nil {
		formats(admin.Command("audit"), "auto", "text", "json")
		if keys := admin.Command("admin-api-keys"); keys != nil {
			formats(keys.Command("cleanup"), "auto", "text", "json")
		}
	}
	if org := root.Command("org"); org != nil {
		formats(org.Command("audit"), "auto", "text", "json")
		if keys := org.Command("keys"); keys != nil {
			formats(keys.Command("cleanup"), "auto", "text", "json")
		}
		if costs := org.Command("costs"); costs != nil {
			formats(costs.Command("report"), "auto", "text", "json")
		}
	}
	if costs := root.Command("costs"); costs != nil {
		report := costs.Command("report")
		formats(report, "auto", "text", "json")
		bind(report, "group-by", []string{"project", "line-item"})
		bind(report, "compare", []string{"previous"})
		bind(report, "export", []string{"csv"})
	}
	if group := root.Command("tokenizer"); group != nil {
		formats(group, "auto", "text")
		for _, name := range []string{"count", "inspect", "encodings", "licenses"} {
			formats(group.Command(name), "auto", "text", "json")
		}
		for _, name := range []string{"count", "inspect"} {
			bind(group.Command(name), "encoding", tokenizer.SupportedEncodings())
		}
	}
	if images := root.Command("images"); images != nil {
		imageModels := []string{openai.ImageModelGPTImage2_6Flare, openai.ImageModelGPTImage2_6Sunburst}
		bind(images.Command("generate"), "model", imageModels)
		bind(images.Command("edit"), "model", imageModels)
		formats(images.Command("preview"), "auto", "text")
		if inline := images.Command("inline"); inline != nil {
			formats(inline.Command("on"), "auto", "text")
			formats(inline.Command("off"), "auto", "text")
		}
	}
	if completions := root.Command("chat:completions"); completions != nil {
		// Export uses this same query flag.
		bind(completions.Command("list"), "order", []string{string(openai.ChatCompletionListParamsOrderAsc), string(openai.ChatCompletionListParamsOrderDesc)})
	}
	if files := root.Command("files"); files != nil {
		bind(files.Command("list"), "order", []string{string(openai.FileListParamsOrderAsc), string(openai.FileListParamsOrderDesc)})
		// The upload contract uses FilePurpose, not FileObjectPurpose. Output
		// purposes belong only in list filters, never upload suggestions.
		// https://developers.openai.com/api/reference/resources/files/methods/create
		purposes := []autocomplete.ShellCompletion{
			{Name: string(openai.FilePurposeAssistants), Usage: "Assistants API input"},
			{Name: string(openai.FilePurposeBatch), Usage: "Batch API input"},
			{Name: string(openai.FilePurposeEvals), Usage: "Evaluation datasets"},
			{Name: string(openai.FilePurposeFineTune), Usage: "Fine-tuning data"},
			{Name: string(openai.FilePurposeUserData), Usage: "General-purpose file"},
			{Name: string(openai.FilePurposeVision), Usage: "Vision fine-tuning images"},
		}
		bindChoices(files.Command("create"), "purpose", purposes)
		bindChoices(files.Command("upload"), "purpose", purposes)
		// A list filter can also select files that the service produced.
		purposes = append(purposes,
			autocomplete.ShellCompletion{Name: string(openai.FileObjectPurposeAssistantsOutput), Usage: "Assistants API output"},
			autocomplete.ShellCompletion{Name: string(openai.FileObjectPurposeBatchOutput), Usage: "Batch API output"},
			autocomplete.ShellCompletion{Name: string(openai.FileObjectPurposeFineTuneResults), Usage: "Fine-tuning results"},
		)
		slices.SortFunc(purposes, func(a, b autocomplete.ShellCompletion) int { return strings.Compare(a.Name, b.Name) })
		bindChoices(files.Command("list"), "purpose", purposes)
	}
	if root.Metadata == nil {
		root.Metadata = map[string]any{}
	}
	root.Metadata["completion-flag-values"] = values
}
