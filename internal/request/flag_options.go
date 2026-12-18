package request

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/debugmiddleware"
	cliinput "github.com/openai/openai-cli/internal/input"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
	"golang.org/x/net/http/httpguts"
)

// PathResolver supplies one required path parameter after validating other request inputs.
type PathResolver struct {
	Flag    string
	Resolve func(context.Context, []option.RequestOption) error
}

// PreparationHooks keeps feature validation and multipart specialization with
// assembly while shared request code owns input precedence and upload cleanup.
type PreparationHooks struct {
	InputContext context.Context
	ResolvePath  *PathResolver
	// LiteralRequestFile keeps exported request data separate from explicit
	// command-line file references, even when stdin is otherwise trusted.
	LiteralRequestFile bool
	DebugCapture       debugmiddleware.CaptureOptions
	PreflightMultipart func(map[string]any) error
	// VariantFields selects validation and binary-path declarations for a resolved request union.
	VariantFields       func(*cli.Command, map[string]any) []cli.Flag
	ValidateCredentials func() error
	// ValidateFileInputs checks wrapped paths after stdin policy and before file expansion.
	ValidateFileInputs func(*cli.Command, map[string]any) error
	// SelectBodyType resolves file unions after stdin policy has checked file
	// paths, but before opening them.
	SelectBodyType func(*cli.Command, map[string]any) (BodyContentType, error)
	// PrepareResolvedInputs can validate or apply defaults after file expansion,
	// while request preparation still owns opened uploads.
	PrepareResolvedInputs func(requestflag.RequestContents) error
	// ResolvedJSONOptions inspects finalized inputs before JSON observers run.
	// Literal headers retain precedence over every returned request option.
	ResolvedJSONOptions func(map[string]any, http.Header, []byte) []option.RequestOption
	// EmbedMultipart owns partial-result cleanup on failure. On success, shared
	// preparation takes responsibility for the returned uploads until encoding.
	// A nil map selects a bodyless transport after consuming all fields locally.
	EmbedMultipart func(map[string]any, *OnceStdinReader) (map[string]any, error)
	Encoding       EncodingHooks
}

// FlagOptions prepares request options from flags and borrowed stdin. Stdin
// classification retains the process stdin probe even when a workflow supplies
// a cancellation-aware reader. ignoreStdin reserves stdin for a binary body.
// Feature callbacks run at the same preflight, credential, expansion, and encoding
// points as ordinary request preparation, before upload ownership transfers.
func FlagOptions(
	cmd *cli.Command,
	nestedFormat apiquery.NestedQueryFormat,
	arrayFormat apiquery.ArrayQueryFormat,
	bodyType BodyContentType,
	ignoreStdin bool,
	stdin io.Reader,
	hooks PreparationHooks,
) (options []option.RequestOption, err error) {
	// Validate literal headers before reading any request input. Flag validators
	// include the supplied value in errors, which can expose credentials.
	headers, err := Headers(cmd)
	if err != nil {
		return nil, err
	}
	headerOptions := HeaderOptions(headers)

	stdinSecurity, err := NewStdinSecurity()
	if err != nil {
		return nil, err
	}

	// Once multipart files have been opened, close them on every error path
	// until ownership is transferred to the multipart request body below.
	var pendingMultipartUploads any
	defer func() {
		if err != nil && pendingMultipartUploads != nil {
			err = errors.Join(err, CloseFileUploads(pendingMultipartUploads))
		}
	}()

	if cmd.Bool("debug") {
		root := cmd.Root()
		sensitiveHeaders, headerValues := SensitiveHeaderInputs(root, os.LookupEnv)
		secrets := ConfiguredCredentials(root, os.LookupEnv)
		selection, configured := ConfiguredProjectContext(root)
		if !configured {
			selection.Organization.Value = root.String("organization")
			selection.Project.Value = root.String("project")
		}
		for _, field := range []struct{ header, id string }{
			{"OpenAI-Organization", selection.Organization.Value},
			{"OpenAI-Project", selection.Project.Value},
		} {
			// The dump trims field whitespace and can rewrite invalid values
			// before the transport rejects them. Hide invalid fields entirely.
			id := strings.Trim(field.id, " \t")
			if !httpguts.ValidHeaderFieldValue(id) || ContainsCredential(id, secrets) || debugmiddleware.ReflectsValue(id, headerValues) {
				sensitiveHeaders = append(sensitiveHeaders, field.header)
			}
		}
		secrets = append(secrets, headerValues...)
		logger := debugmiddleware.NewRequestLoggerWithOptions(hooks.DebugCapture, sensitiveHeaders...)
		logger.ContainsCredential = func(value string) bool { return ReflectsCredential(value, secrets) }
		options = append(options, option.WithMiddleware(logger.Middleware()))
	}

	requestContents := requestflag.ExtractRequestContents(cmd)

	// Translate inner-field aliases in YAML values that came from flags (e.g.
	// `--parent '{"alias": val}'` resolving to the canonical inner field).
	if bodyMap, ok := requestContents.Body.(map[string]any); ok {
		ApplyDataAliases(cmd, bodyMap)
	}
	// Resolve explicit consumers before attempting automatic whole-request input.
	// FileInput values must retain their literal path semantics during inspection.
	if err := WrapFileInputValues(cmd, &requestContents, stdinSecurity); err != nil {
		return nil, err
	}
	explicitStdin, err := StdinConsumers(requestContents, ignoreStdin)
	if err != nil {
		return nil, err
	}

	ctx := hooks.InputContext
	if ctx == nil {
		ctx = context.Background()
	}
	stdinConsumedByPipe := false
	hasRequestFile := RequestFileFlag(cmd) != nil && cmd.IsSet("request-file")
	if hasRequestFile {
		if hooks.LiteralRequestFile {
			stdinSecurity.enabled = true
		}
		object, err := readRequestFile(ctx, cmd.String("request-file"), stdin, explicitStdin)
		if err != nil {
			return nil, err
		}
		if err := validateRequestDocument(cmd, object); err != nil {
			return nil, err
		}
		if err := mergeRequestObject(cmd, object, &requestContents, stdinSecurity, bodyType != EmptyBody); err != nil {
			return nil, errors.New("invalid request parameters in --request-file")
		}
	} else if bodyType != ApplicationOctetStream && !ignoreStdin && explicitStdin == 0 && cliinput.IsPiped(os.Stdin) {
		stdinConsumedByPipe, err = ReadPipedInput(ctx, cmd, stdin, &requestContents, stdinSecurity, bodyType != EmptyBody)
		if err != nil {
			return nil, err
		}
	}

	// Feature preflight owns branch-aware requirements and their error ordering.
	// Run it before generic presence checks, credentials, or file expansion.
	if bodyType == MultipartFormEncoded {
		if bodyMap, ok := requestContents.Body.(map[string]any); ok {
			if hooks.PreflightMultipart != nil {
				if err := hooks.PreflightMultipart(bodyMap); err != nil {
					return nil, err
				}
			}
		}
	}

	fields := cmd
	if body, ok := requestContents.Body.(map[string]any); ok && hooks.VariantFields != nil {
		// Parsing and dispatch keep the original command. Only required fields and
		// file-input wrapping depend on the request representation.
		fields = &cli.Command{Flags: hooks.VariantFields(cmd, body)}
	}
	if missingFlags := requestflag.GetMissingRequiredFlags(fields, requestContents.Body); len(missingFlags) > 0 {
		names := make([]string, 0, len(missingFlags))
		for _, flag := range missingFlags {
			if hooks.ResolvePath == nil || hooks.ResolvePath.Flag != flag.Names()[0] {
				names = append(names, flag.Names()[0])
			}
		}
		if len(names) > 0 {
			return nil, &MissingRequiredFlagsError{Names: names}
		}
	}

	if hooks.ValidateCredentials != nil {
		if err := hooks.ValidateCredentials(); err != nil {
			return nil, err
		}
	}

	// FileInput values are file paths, so wrap trusted values with FilePathValue
	// for automatic expansion. In untrusted-stdin mode, reject piped values.
	if err := WrapFileInputValues(fields, &requestContents, stdinSecurity); err != nil {
		return nil, err
	}
	if body, ok := requestContents.Body.(map[string]any); ok && bodyType == MultipartFormEncoded && hooks.ValidateFileInputs != nil {
		if err := hooks.ValidateFileInputs(cmd, body); err != nil {
			return nil, err
		}
	}
	resolvedStdin, err := StdinConsumers(requestContents, ignoreStdin)
	if err != nil {
		return nil, err
	}
	if hasRequestFile && explicitStdin == 0 && resolvedStdin > 0 {
		return nil, errors.New("to read a field from stdin, use a named --request-file and pass the field explicitly with @-")
	}

	// Determine stdin availability for FileInput params that use "-".
	var stdinReader OnceStdinReader
	if ignoreStdin {
		stdinReader = OnceStdinReader{FailureReason: "stdin is already being used for the request body"}
	} else if stdinConsumedByPipe {
		stdinReader = OnceStdinReader{FailureReason: "stdin was already consumed by piped YAML/JSON input"}
	} else {
		stdinReader = OnceStdinReader{Reader: stdin}
	}

	bodyMap, bodyIsMap := requestContents.Body.(map[string]any)
	if bodyIsMap && hooks.SelectBodyType != nil {
		bodyType, err = hooks.SelectBodyType(cmd, bodyMap)
		if err != nil {
			return nil, err
		}
	}

	embedStyle := EmbedText
	if bodyType == ApplicationOctetStream || bodyType == MultipartFormEncoded {
		embedStyle = EmbedIOReader
	}

	var embedded any
	if bodyType == MultipartFormEncoded && bodyIsMap && hooks.EmbedMultipart != nil {
		var form map[string]any
		form, err = hooks.EmbedMultipart(bodyMap, &stdinReader)
		if form == nil {
			bodyType = EmptyBody
		} else {
			embedded = form
		}
	} else {
		embedded, err = EmbedRequestFiles(cmd, requestContents.Body, "body", embedStyle, &stdinReader)
	}
	if err != nil {
		return nil, err
	}
	requestContents.Body = embedded
	// Structured source maps become available only after their source is resolved.
	if resolvedBody, ok := embedded.(map[string]any); ok {
		ApplyDataAliases(cmd, resolvedBody)
	}
	if bodyType == MultipartFormEncoded {
		pendingMultipartUploads = embedded
	}

	if headersWithFiles, err := EmbedRequestFiles(cmd, requestContents.Headers, "header", EmbedText, &stdinReader); err != nil {
		return nil, err
	} else {
		requestContents.Headers = headersWithFiles.(map[string]any)
	}
	if queriesWithFiles, err := EmbedRequestFiles(cmd, requestContents.Queries, "query", EmbedText, &stdinReader); err != nil {
		return nil, err
	} else {
		requestContents.Queries = queriesWithFiles.(map[string]any)
	}

	encoding := hooks.Encoding
	if hooks.PrepareResolvedInputs != nil {
		if err := hooks.PrepareResolvedInputs(requestContents); err != nil {
			return nil, err
		}
	}
	if hooks.ResolvePath != nil {
		if err := hooks.ResolvePath.Resolve(ctx, headerOptions); err != nil {
			return nil, err
		}
	}
	var jsonOptions []option.RequestOption
	if hooks.ResolvedJSONOptions != nil {
		// Use the serialization boundary once, after validation and stream resolution.
		// Copy the observer slice so repeated calls never retain this request's closure.
		encoding.ObserveJSON = append([]func([]byte){func(body []byte) {
			jsonOptions = hooks.ResolvedJSONOptions(requestContents.Headers, headers, body)
		}}, encoding.ObserveJSON...)
	}
	encodedOptions, err := EncodeOptions(cmd, requestContents, nestedFormat, arrayFormat, bodyType, encoding)
	if err != nil {
		return nil, err
	}
	if bodyType == MultipartFormEncoded {
		pendingMultipartUploads = nil // the multipart request body owns them now.
	}
	options = append(options, encodedOptions...)
	options = append(options, jsonOptions...)

	return append(options, headerOptions...), nil
}
