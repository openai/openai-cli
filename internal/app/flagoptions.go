package app

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/batches"
	"github.com/openai/openai-cli/internal/commands/files"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/commands/skills"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	"github.com/openai/openai-cli/internal/modeldefaults"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// Temporary aliases for the generated runtime bridge. Migrate generated callers
// through their producer before removing these names.
type BodyContentType = requestconfig.BodyContentType

const (
	EmptyBody              = requestconfig.EmptyBody
	MultipartFormEncoded   = requestconfig.MultipartFormEncoded
	ApplicationJSON        = requestconfig.ApplicationJSON
	ApplicationOctetStream = requestconfig.ApplicationOctetStream
)

const requestInputContextKey = "openai-request-input-context"

func FlagOptions(
	cmd *cli.Command,
	nestedFormat apiquery.NestedQueryFormat,
	arrayFormat apiquery.ArrayQueryFormat,
	bodyType BodyContentType,

	// Leave stdin available when another consumer owns it.
	ignoreStdin bool,
	observeJSON ...func([]byte),
) (options []option.RequestOption, err error) {
	return flagOptionsWithStdin(cmd, nestedFormat, arrayFormat, bodyType, ignoreStdin, os.Stdin, observeJSON...)
}

// Start with the common request hooks, then select the overrides for this
// route. The request package owns when they run and the lifetime of uploads.
func requestPreparationHooks(ctx context.Context, cmd *cli.Command, bodyType BodyContentType, decisions bool) requestconfig.PreparationHooks {
	hooks := requestconfig.PreparationHooks{
		InputContext:        ctx,
		LiteralRequestFile:  decisions,
		PreflightMultipart:  func(body map[string]any) error { return audio.PreflightVoiceBody(cmd, body) },
		ValidateFileInputs:  files.ValidateUploadPath,
		ValidateCredentials: func() error { return admin.CheckCredentials(cmd) },
		PrepareResolvedInputs: func(contents requestflag.RequestContents) error {
			if decisions && cmd.IsSet("request-file") {
				return restoreDecisionImages(ctx, contents.Body, cmd.StringSlice("image"))
			}
			if err := admin.PrepareOrgProjectCreate(cmd, contents.Body); err != nil {
				return err
			}
			if err := prepareResponsesCreateInputs(cmd, contents.Body); err != nil {
				return err
			}
			return files.ValidatePurpose(cmd, contents)
		},
		ResolvedJSONOptions: func(parameters map[string]any, headers http.Header, body []byte) []option.RequestOption {
			batches.ObserveCreateInput(cmd, body)
			if request := certificateRequestFrom(ctx); request != nil {
				return request.options(cmd, body)
			}
			return agentsResolvedRequestOptions(cmd, parameters, headers, body)
		},
		Encoding: requestconfig.EncodingHooks{
			PrepareMultipart: func(body map[string]any) error { return images.PrepareMultipartBody(cmd, body) },
			ValidateJSON: func(body []byte) error {
				if err := admin.ValidateExternalKeyCreate(cmd, body); err != nil {
					return err
				}
				if err := webhooks.ValidateRequestEvents(cmd, body); err != nil {
					return err
				}
				return validateProjectAPIKeyUpdate(cmd, body)
			},
			ObserveMultipart: func(body io.Closer) { images.ObserveMultipart(cmd, body) },
		},
	}
	if cmd.IsSet("store-name") && cmd.Metadata[storeLookupKey] == true {
		hooks.ResolvePath = &requestconfig.PathResolver{Flag: "vector-store-id", Resolve: func(ctx context.Context, headers []option.RequestOption) error {
			return resolveVectorStore(ctx, cmd, headers)
		}}
	}
	if images.PreparingEdit(cmd) {
		hooks.PreflightMultipart = func(body map[string]any) error { return images.PreflightEdit(cmd, body) }
		hooks.VariantFields = images.EditRequestFields
		hooks.SelectBodyType = images.EditBodyType
		hooks.Encoding.ValidateJSON = images.ValidateEditReferences
	}
	if audio.IsVoiceAction(cmd) {
		hooks.EmbedMultipart = func(body map[string]any, stdin *requestconfig.OnceStdinReader) (map[string]any, error) {
			return audio.EmbedVoiceBody(cmd, body, stdin)
		}
	}
	if bodyType == ApplicationJSON && isSkillCreate(cmd) {
		hooks.SelectBodyType = selectSkillZIP
		hooks.EmbedMultipart = func(body map[string]any, stdin *requestconfig.OnceStdinReader) (map[string]any, error) {
			return embedSkillZIP(cmd, body, stdin)
		}
	}
	return hooks
}

// Keep request parsing and stdin ownership shared when a local workflow needs
// a cancellable reader. Generated callers retain their ordinary stdin reader.
func flagOptionsWithStdin(
	cmd *cli.Command,
	nestedFormat apiquery.NestedQueryFormat,
	arrayFormat apiquery.ArrayQueryFormat,
	bodyType BodyContentType,
	ignoreStdin bool,
	stdin io.Reader,
	observeJSON ...func([]byte),
) (options []option.RequestOption, err error) {
	stdin = files.RequestInput(cmd, stdin)
	captureOptions, err := debugCaptureOptions(cmd)
	if err != nil {
		return nil, err
	}
	if prepared, ok, err := images.ConsumeSavingRequest(cmd, nestedFormat, arrayFormat, bodyType, ignoreStdin); ok {
		return prepared, err
	}
	ctx, _ := cmd.Metadata[requestInputContextKey].(context.Context)
	decisions := cmd.Name == "create" && localcommands.ResourceName(cmd) == "decisions"
	if decisions && cmd.IsSet("image") && !cmd.IsSet("request-file") {
		return nil, &localcommands.LocalError{Message: "Use --image with --request-file PATH or --request-file -."}
	}
	hooks := requestPreparationHooks(ctx, cmd, bodyType, decisions)
	hooks.DebugCapture = captureOptions
	hooks.Encoding.ObserveJSON = observeJSON

	// Translation and speech retain per-request state for the SDK options
	// applied after preparation. Keep it local to this invocation.
	var translation audio.FileTranslation
	fileTranslation := bodyType == MultipartFormEncoded && localcommands.ResourceName(cmd) == "audio:translations" && (cmd.Name == "create" || cmd.Name == "translate")
	if fileTranslation {
		hooks.EmbedMultipart = func(body map[string]any, stdin *requestconfig.OnceStdinReader) (map[string]any, error) {
			if ctx == nil {
				ctx = context.Background()
			}
			return translation.Embed(ctx, cmd, body, stdin)
		}
	}
	var speechBody []byte
	var speechModelFile bool
	speechRequest := bodyType == ApplicationJSON && audio.IsSpeechRequest(cmd)
	if speechRequest {
		// Check the winning value after stdin policy, before shared file expansion.
		hooks.SelectBodyType = func(_ *cli.Command, body map[string]any) (BodyContentType, error) {
			model, _ := body["model"].(string)
			speechModelFile = strings.HasPrefix(model, "@")
			return bodyType, nil
		}
		hooks.Encoding.ObserveJSON = append([]func([]byte){func(body []byte) { speechBody = body }}, observeJSON...)
	}
	ignoreStdin = ignoreStdin || localcommands.IsAsk(cmd)
	options, err = requestconfig.FlagOptions(cmd, nestedFormat, arrayFormat, bodyType, ignoreStdin, stdin, hooks)
	if err != nil {
		return nil, err
	}
	// Generated streaming actions use bool for query parameters and *bool
	// for bodies after request files, stdin and flags have merged.
	if stream, _ := cmd.Value("stream").(*bool); cmd.Bool("stream") || stream != nil && *stream {
		// Decode line endings outside diagnostics so captures see the original wire bytes.
		options = append([]option.RequestOption{option.WithMiddleware(requireEventStream)}, options...)
	}
	if fileTranslation {
		options = translation.Options(cmd, audio.TranslationOptions{
			DefaultRequestOptions:  GetDefaultRequestOptions,
			AuthenticationGuidance: translationAuthenticationGuidance,
		}, options)
	}
	if speechRequest {
		return audio.SpeechModelOptions(speechBody, speechModelFile, options, func() []option.RequestOption { return GetDefaultRequestOptions(cmd) })
	}
	if bodyType == EmptyBody && cmd.Metadata[listPagerMetadata] == true {
		// Scope the automatic size to requests that use the owning command's flags.
		// The same SDK client can also perform independently bound lookups.
		options = append(options, option.WithMiddleware(boundListRequest(cmd)))
	}
	if validate := typedPageResponse(cmd); validate != nil {
		options = append(options, option.WithMiddleware(validate))
	} else if singleJSONResponse(cmd) {
		options = append(options, option.WithMiddleware(observeResponseBounds))
	}
	return options, nil
}

func prepareResponsesCreateInputs(cmd *cli.Command, body any) error {
	ask := localcommands.IsAsk(cmd)
	if cmd.Name != "create" && cmd.Name != "use" && !ask {
		return nil
	}
	resource := localcommands.ResourceName(cmd)
	if cmd.Name == "use" {
		if resource != "skills" {
			return nil
		}
		if err := skills.PrepareUse(cmd, body); err != nil {
			return err
		}
		resource = "responses"
	}
	if resource != "responses" && resource != "beta:responses" {
		return nil
	}
	fields, ok := body.(map[string]any)
	if !ok {
		return nil
	}
	if ask {
		if err := localcommands.PrepareAsk(cmd, fields); err != nil {
			return err
		}
	}
	host := openAIBaseHost(cmd.Root())
	if host == "" {
		return nil
	}
	// GPT-6.2 Sol supports global endpoints and US and EU data residency.
	defaultModel := resource == "responses" &&
		(host == "api.openai.com" || host == "mtls.api.openai.com" || host == "us.api.openai.com" || host == "eu.api.openai.com")
	// Streaming controls cannot select a model. Other fields may select saved
	// context, or may need server validation, including malformed values.
	if len(fields) == 0 || responsesOnlyStreamingControls(fields) {
		missing := &requestconfig.MissingRequiredFlagsError{Names: []string{"model"}}
		if defaultModel {
			return &clihelp.MissingInputError{Cause: missing, Message: "Add --input to create a response with the default model."}
		}
		return missing
	}
	if defaultModel {
		applyResponsesDefaultModel(fields)
	}
	return nil
}

func applyResponsesDefaultModel(fields map[string]any) {
	// Preserve both explicit model values and any server-selected saved context.
	for _, key := range []string{"model", "prompt", "previous_response_id", "conversation"} {
		if _, supplied := fields[key]; supplied {
			return
		}
	}
	// Apply the default to fresh requests with text or input items. Leave input
	// validation and errors for other body shapes to the existing API path.
	switch input := fields["input"].(type) {
	case string:
		if strings.TrimSpace(input) == "" {
			return
		}
	case []any:
		if len(input) == 0 {
			return
		}
	default:
		return
	}
	fields["model"] = modeldefaults.Responses
}

func responsesOnlyStreamingControls(fields map[string]any) bool {
	if len(fields) > 2 {
		return false
	}
	var streaming bool
	switch stream := fields["stream"].(type) {
	case bool:
		streaming = stream
	case *bool:
		if stream == nil {
			return false
		}
		streaming = *stream
	default:
		return false
	}
	if len(fields) == 1 {
		return true
	}
	options, ok := fields["stream_options"].(map[string]any)
	if !streaming || !ok {
		return false
	}
	_, obfuscation := options["include_obfuscation"].(bool)
	return len(options) == 0 || len(options) == 1 && obfuscation
}
