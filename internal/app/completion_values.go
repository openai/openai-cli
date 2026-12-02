package app

import (
	"slices"

	"github.com/openai/openai-cli/internal/commands/usage"
	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/openai/openai-go/v3"
	"github.com/urfave/cli/v3"
)

// configureCompletionValues binds suggestions to flag identity, not a shared
// name or help prose. Suggestions never restrict accepted request values.
func configureCompletionValues(root *cli.Command) {
	values := make(map[cli.Flag][]string)
	bind := func(command *cli.Command, name string, choices []string) {
		if command == nil {
			return
		}
		for _, flag := range command.Flags {
			if slices.Contains(flag.Names(), name) {
				values[flag] = slices.Clone(choices)
			}
		}
	}
	bind(root, "format", OutputFormats)
	bind(root, "format-error", OutputFormats)
	// Bind the original API flags. Nested routes and task shortcuts share them.
	if projects := root.Command("admin:organization:projects"); projects != nil {
		bind(projects.Command("setup"), "role", []string{"member", "owner"})
	}
	if group := root.Command("admin:organization:usage"); group != nil {
		report := group.Command("report")
		bind(report, "group-by", []string{"project", "user", "api-key", "model"})
		bind(report, "export", []string{"csv"})
		bind(report, "activity", usage.ReportActivities())
	}
	bindCreateModel := func(resource string, models ...string) {
		if command := root.Command(resource); command != nil {
			bind(command.Command("create"), "model", models)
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
	bindCreateModel("responses", textModels...)
	bindCreateModel("chat:completions", textModels...)
	bindCreateModel("embeddings", openai.EmbeddingModelTextEmbedding3Large, openai.EmbeddingModelTextEmbedding3Small)
	bindCreateModel("moderations", openai.ModerationModelOmniModerationLatest)
	bindCreateModel("audio:transcriptions", openai.AudioModelGPTTranscribe)
	bindCreateModel("audio:speech", modeldefaults.Speech, openai.SpeechModelGPT4oMiniTTS)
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
	if costs := root.Command("costs"); costs != nil {
		report := costs.Command("report")
		formats(report, "auto", "text", "json")
		bind(report, "group-by", []string{"project"})
		bind(report, "export", []string{"csv"})
	}
	if tokenizer := root.Command("tokenizer"); tokenizer != nil {
		formats(tokenizer, "auto", "text")
		for _, name := range []string{"count", "inspect", "encodings", "licenses"} {
			formats(tokenizer.Command(name), "auto", "text", "json")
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
	if files := root.Command("files"); files != nil {
		// The upload contract uses FilePurpose, not FileObjectPurpose. Output
		// purposes belong only in list filters, never upload suggestions.
		// https://developers.openai.com/api/reference/resources/files/methods/create
		purposes := []string{
			string(openai.FilePurposeAssistants), string(openai.FilePurposeBatch),
			string(openai.FilePurposeEvals), string(openai.FilePurposeFineTune),
			string(openai.FilePurposeUserData), string(openai.FilePurposeVision),
		}
		bind(files.Command("create"), "purpose", purposes)
		bind(files.Command("upload"), "purpose", purposes)
		// List accepts a free-form purpose filter. Include known stored purposes.
		// https://developers.openai.com/api/reference/resources/files/methods/list
		purposes = append(purposes,
			string(openai.FileObjectPurposeAssistantsOutput),
			string(openai.FileObjectPurposeBatchOutput),
			string(openai.FileObjectPurposeFineTuneResults),
		)
		slices.Sort(purposes)
		bind(files.Command("list"), "purpose", purposes)
	}
	if root.Metadata == nil {
		root.Metadata = map[string]any{}
	}
	root.Metadata["completion-flag-values"] = values
}
