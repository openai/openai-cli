package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	batchcommands "github.com/openai/openai-cli/internal/commands/batches"
	"github.com/openai/openai-cli/internal/commands/vectorstores"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// apiErrorValue preserves API error data when available. Proxies and gateways
// can return HTML, plain text, or an empty body; these still need a structured
// diagnostic. The fallback uses only the HTTP status, never response contents,
// request URLs, or credentials.
func apiErrorValue(apierr *openai.Error) gjson.Result {
	raw := apierr.RawJSON()
	if gjson.Valid(raw) {
		value := gjson.Parse(raw)
		hasDetails := value.Type != gjson.Null
		if value.IsObject() {
			hasDetails = false
			value.ForEach(func(_, _ gjson.Result) bool {
				hasDetails = true
				return false
			})
		}
		if hasDetails {
			return value
		}
	}
	message := fmt.Sprintf("HTTP %d", apierr.StatusCode)
	if reason := http.StatusText(apierr.StatusCode); reason != "" {
		message += " " + reason
	}
	message += ": the server returned no usable JSON error details."
	// Integer and string fields cannot fail JSON encoding.
	data, _ := json.Marshal(struct {
		StatusCode int    `json:"status_code"`
		Message    string `json:"message"`
	}{apierr.StatusCode, message})
	return gjson.ParseBytes(data)
}

// errorOutputFormat resolves the requested error format, inheriting an explicit
// machine-readable output format unless --format-error overrides it.
func errorOutputFormat(root *cli.Command) string {
	format := root.String("format-error")
	if !root.IsSet("format-error") && root.IsSet("format") {
		switch strings.ToLower(root.String("format")) {
		case "json", "jsonl", "raw", "yaml":
			format = root.String("format")
		}
	}
	return resolvedOutputFormat(ShowJSONOpts{Format: format, Transform: root.String("transform-error")})
}

// ShowCommandError presents a failure without changing its identity or exit code.
// Explicit data formats preserve the API payload. Human summaries never echo API
// prose, request values, URLs or arbitrary local diagnostics. Both renderer sinks
// use out, including explorer output and warnings. Writer failures are returned.
func ShowCommandError(root *cli.Command, failure error, out io.Writer) error {
	return batchcommands.WithErrorOutput(failure, out, func(ctx context.Context, destination io.Writer) error {
		return showCommandError(ctx, root, failure, destination)
	})
}

// ShowCommandErrorFallback keeps secondary cancellation diagnostics bounded too.
// Its result retains the original presentation failure and any fallback failure.
func ShowCommandErrorFallback(failure, presentationErr error, out io.Writer) error {
	fallbackErr := batchcommands.WithErrorOutput(failure, out, func(_ context.Context, destination io.Writer) error {
		_, err := fmt.Fprintln(destination, "Could not display the error.")
		return err
	})
	return errors.Join(presentationErr, fallbackErr)
}

func showCommandError(ctx context.Context, root *cli.Command, failure error, out io.Writer) error {
	if failure == nil {
		return nil
	}
	if handled, err := admin.ShowAdminKeyCreateError(root, failure, out); handled {
		return err
	}
	var exit cli.ExitCoder
	if errors.As(failure, &exit) && exit.Error() == "" {
		// Completion uses empty ExitCoder messages for its protocol statuses.
		return nil
	}
	format := errorOutputFormat(root)
	if format == "explore" && (batchcommands.InterruptedError(failure) ||
		schemaSelected(root) && (errors.Is(failure, context.Canceled) || errors.Is(failure, context.DeadlineExceeded))) {
		format = "json"
	}
	// A rejected format can still be present in the parsed flag state. Present
	// its validation error using text, rather than failing to render it again.
	if !slices.Contains(OutputFormats, format) {
		format = "text"
	}
	var apierr *openai.Error
	isAPI := errors.As(failure, &apierr)
	var streamerr *ssestream.StreamError
	isStream := !errors.Is(failure, context.Canceled) && errors.As(failure, &streamerr)
	var duplicateFailure *vectorstores.DuplicateError
	var limitsFailure *limitsWorkflowFailure
	if errors.As(failure, &limitsFailure) || errors.As(failure, &duplicateFailure) {
		// Aggregate source failures retain their causes, but expose only the
		// workflow's safe outcome. Individual API payloads are not the result.
		isAPI, isStream = false, false
	}
	if format == "text" && root.String("transform-error") == "" {
		presenter := clihelp.NewSuggestedText(out, root)
		command := commandErrorContext(root, failure)
		autoHelp := false
		localRequired := false
		interrupted := errors.Is(failure, context.Canceled) || errors.Is(failure, context.DeadlineExceeded)
		apiHelp := isAPI && !interrupted && command != root && apiMissingRequiredInput(apierr)
		surface := shellError
		if apiHelp {
			surface = shellErrorWithHelp
		}
		message := ""
		var batchFailure *batchcommands.WorkflowError
		if limitsFailure != nil {
			message = limitsFailure.Error()
			if limitsFailure.humanDetail != "" {
				message += "\n" + limitsFailure.humanDetail
			}
		} else if errors.As(failure, &batchFailure) {
			message = batchcommands.WorkflowErrorMessage(failure)
			var storage *readable.JSONStreamStorageError
			if errors.As(failure, &storage) && !strings.Contains(message, storage.Error()) {
				message += "\n" + storage.Error()
			}
			if isAPI && !errors.Is(failure, context.Canceled) {
				autoHelp = apiHelp
				// Workflow wrappers can already include guidance from this cause,
				// before the outer command adds presentation context.
				included := readableAPIErrorMessage(root, batchFailure.Unwrap(), apierr)
				if !strings.Contains(message, included) {
					message += "\n" + readableAPIErrorMessageTo(root, failure, apierr, surface, presenter)
				}
			}
			// Workflow outcomes must not hide safe, known transport guidance.
			// Keep API details and explicit machine error contracts unchanged.
			if !isAPI && !errors.Is(failure, context.Canceled) && message != "" {
				var transport *url.Error
				var network *net.OpError
				var timeout net.Error
				cause := batchFailure.Unwrap()
				switch {
				case errors.As(cause, &transport):
					message += "\n" + localErrorMessage(root, transport, presenter)
				case errors.As(cause, &network):
					message += "\n" + localErrorMessage(root, network, presenter)
				case errors.As(cause, &timeout) && timeout.Timeout():
					message += "\n" + localErrorMessage(root, timeout, presenter)
				}
			}
		} else if isAPI && !errors.Is(failure, context.Canceled) {
			autoHelp = apiHelp
			message = readableAPIErrorMessageTo(root, failure, apierr, surface, presenter)
		} else if isStream {
			message = readableStreamErrorText
		} else if missing := missingRequiredInputMessage(command, failure); missing != "" && !interrupted {
			message, autoHelp, localRequired = missing, true, true
		} else {
			message = readableLocalErrorMessage(root, failure, presenter)
		}
		var export *storedCompletionExportError
		if errors.As(failure, &export) && !strings.Contains(message, export.Error()) {
			// Keep the safe API or transport guidance alongside the export
			// outcome. Structured errors retain the original API payload.
			message += "\n" + export.Error()
		}
		var missingInput *clihelp.MissingInputError
		if !isAPI && !isStream && !interrupted && errors.As(failure, &missingInput) {
			autoHelp = true
			if missingInput.Message != "" {
				message = missingInput.Message
			}
		}
		if !isAPI && !interrupted && command != root {
			if parameter, missing := missingStreamParameter(failure, streamerr); missing {
				flag, _ := clioutput.ParameterFlag(command, parameter)
				message = readableMissingInput(flag) + "\n" + message
				autoHelp = true
			}
		}
		if autoHelp {
			if err := presenter.WriteText(message + "\n\n"); err != nil {
				return err
			}
			if localRequired {
				return clihelp.WriteRequiredInputHelp(ctx, command, failure, out)
			}
			return clihelp.WriteCommandHelp(ctx, command, out)
		}
		return presenter.WriteText(message)
	}
	var value gjson.Result
	if isAPI {
		value = apiErrorValue(apierr)
	} else if isStream && gjson.ValidBytes(streamerr.Event.Data) {
		// A stream can fail after HTTP 200. Preserve its whole event payload,
		// including the error envelope and unknown fields, without inventing
		// an HTTP failure status. Extraction paths are relative to this event.
		value = gjson.ParseBytes(streamerr.Event.Data)
	} else if limitsFailure == nil && (root.IsSet("format-error") || root.String("transform-error") != "") {
		// Ordinary stream results already appear on stdout in inherited data
		// formats. Only explicit error options request their original payload on stderr.
		var result *clioutput.StreamResultError
		if errors.As(failure, &result) && !errors.Is(failure, context.Canceled) && !errors.Is(failure, context.DeadlineExceeded) {
			value = result.Event
		}
	}
	if value.Type == gjson.Null {
		// A string-only payload cannot fail encoding. Do not fabricate status
		// codes for decoding or transport failures that discarded the response.
		message := readableStreamErrorMessage
		if !isStream {
			message = localErrorMessage(root, failure)
		}
		data, _ := json.Marshal(struct {
			Message string `json:"message"`
		}{message})
		value = gjson.ParseBytes(data)
	}
	value = batchcommands.WaitErrorValue(failure, value)
	value = batchcommands.SubmissionErrorValue(failure, value)
	return ShowJSON(value, ShowJSONOpts{
		Context: outputPolicyContext(ctx, root), Operation: "", OutputKind: OutputUnspecified,
		Format: format, ExplicitFormat: root.IsSet("format-error") || root.IsSet("format"),
		Stdout: out, Stderr: out, Title: "Error", Transform: root.String("transform-error"),
	})
}

// Keep the existing structured fallback payload independent of human guidance.
const readableStreamErrorMessage = "The response stream failed. Output may be incomplete.\nFor API error details, add --format-error json."
const readableStreamErrorText = "The response stream failed.\nOutput may be incomplete.\nAPI error details: --format-error json."

type apiErrorSurface int

const (
	shellError apiErrorSurface = iota
	workspaceError
	shellErrorWithHelp
)

func readableAPIErrorMessage(root *cli.Command, failure error, apierr *openai.Error) string {
	return readableAPIErrorMessageTo(root, failure, apierr, shellError)
}

func readableAPIErrorMessageTo(root *cli.Command, failure error, apierr *openai.Error, surface apiErrorSurface, output ...io.Writer) string {
	requestID := clioutput.APIRequestID(root, apierr)
	message := readableAPIStatusMessage(root, failure, apierr, surface, requestID, output...)
	// Workflow messages contain fixed local stage/outcome guidance. Preserve
	// the underlying API error for structured formats and error identity.
	var workflow *webhooks.WorkflowError
	if errors.As(failure, &workflow) {
		message = workflow.Error() + "\n" + message
	}
	var details []string
	if apierr.StatusCode > 0 {
		status := fmt.Sprintf("HTTP %d", apierr.StatusCode)
		if reason := http.StatusText(apierr.StatusCode); reason != "" {
			status += ": " + reason
		}
		details = append(details, status+".")
	}
	if requestID != "" {
		details = append(details, "Request ID: "+requestID)
	}
	if len(details) != 0 {
		message += "\n\n" + strings.Join(details, "\n")
	}
	// Credential recovery already supplies the next step. Avoid burying it
	// among unrelated format options; explicit machine output remains available.
	if surface == workspaceError || apierr.StatusCode == http.StatusUnauthorized || apierr.StatusCode == http.StatusForbidden {
		return message
	}
	return message + "\nAPI error details: --format-error json."
}

func readableAPIStatusMessage(root *cli.Command, failure error, apierr *openai.Error, surface apiErrorSurface, requestID string, output ...io.Writer) string {
	const billingSupport = "https://help.openai.com/en/articles/6614161-how-can-i-contact-support"
	if apierr.StatusCode == http.StatusBadRequest || apierr.StatusCode == http.StatusUnauthorized || apierr.StatusCode == http.StatusForbidden {
		var project string
		switch apierr.Code {
		case "mismatched_project":
			project = "The selected project does not match this credential.\nCheck the OpenAI-Project header, --project, or OPENAI_PROJECT_ID."
		case "invalid_project":
			project = "The API could not use the requested project.\nCheck the project ID, its organization, and this credential's access."
		case "not_authorized_invalid_project":
			project = "This credential cannot access the requested project.\nCheck the project's status and select a project this credential can access."
		}
		if project != "" {
			return project + apiRecoveryStep(root, surface, output, "Project settings", "--help --project")
		}
	}
	var message string
	switch apierr.StatusCode {
	case http.StatusUnauthorized:
		message = readableAPIAuthenticationMessage(root, failure, apierr, surface, output...)
	case http.StatusForbidden:
		switch apierr.Code {
		case "invalid_project_invite":
			command := commandErrorContext(root, failure)
			if command.Name == "create" && localcommands.ResourceName(command) == "admin:organization:invites" {
				return "The invite refers to an unavailable project.\nCheck the project IDs in the invite's --project entries. Use active projects in this organization." +
					apiRecoveryStep(root, surface, output, "Invite options", "help admin invites create")
			}
		case "unsupported_country_region_territory":
			message := "This API endpoint does not support requests from this country or region."
			if apiAuthenticationCustomBase(root) {
				message += "\nCheck which regions your API provider supports."
			} else {
				message += "\nSupported locations: https://developers.openai.com/api/docs/supported-countries"
			}
			return message + apiRecoveryStep(root, surface, output, "Endpoint settings", "--help --base-url")
		}
		message = readablePermissionRecovery(root, failure, apierr, surface, output...)
	case http.StatusNotFound:
		message = "The requested resource is unavailable.\nCheck the resource or model ID and your key's access to it."
		command := commandErrorContext(root, failure)
		resource := localcommands.ResourceName(command)
		if resource == "videos" && command.Name == "list" {
			message = readableVideosListNotFound(apierr)
		} else if resource == "admin:organization:projects:service-tier-settings" && (command.Name == "retrieve" || command.Name == "update") {
			message = "The API could not retrieve the project's service tier settings."
			if command.Name == "update" {
				message = "The API did not confirm the project service tier update. Check the settings before retrying."
			}
			message += "\nCheck --project-id with the same Admin key, organization and API address." +
				apiRecoveryStep(root, surface, output, "Project lookup", "help admin projects retrieve") +
				"\nIf the project is accessible, check whether this API supports project service tier settings."
		} else if command.Name == "retrieve" && (resource == "responses" || resource == "beta:responses") {
			path := strings.TrimPrefix(command.FullName(), command.Root().Name+" ")
			help := apiRecoveryInstruction(command, output, "help --all "+path, "To see the lookup options, run ", "For lookup options, ")
			message = "The API could not retrieve the stored Response.\n" +
				"Check the Response ID from the create result. Use the same project and API address.\n" +
				help
		} else if apierr.Code == "model_not_found" {
			message = readableMissingModel(command) + modelListRecoveryStep(root, surface, output)
		} else if resource == "models" && command.Name == "retrieve" {
			message += modelListRecoveryStep(root, surface, output)
		} else if guidance := missingResourceLookup(root, command, surface, output); guidance != "" {
			message = guidance
		} else if guidance := readableSpendNotFoundMessage(root, failure, output...); guidance != "" {
			message = guidance
		}
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		if apierr.StatusCode == http.StatusBadRequest && apierr.Code == "billing_hard_limit_reached" && apierr.Type == "billing_limit_user_error" {
			message = "The API reported a billing problem.\nAsk your billing administrator to confirm which organization and funding source pay for this request and what needs to change."
			if fromOpenAIEndpoint(root, apierr) {
				message += "\n" + billingSupport
			}
			break
		}
		var contextual *commandError
		var command *cli.Command
		if errors.As(failure, &contextual) {
			command = contextual.command
		}
		if apierr.Code == "model_not_found" {
			message = readableMissingModel(command) + modelListRecoveryStep(root, surface, output)
		} else if surface == shellErrorWithHelp {
			message = readableAPIArgumentSummary(apierr, command)
		} else {
			message = readableAPIArgumentMessage(apierr, command, output...)
		}
	case http.StatusTooManyRequests:
		const funding = "Confirm which organization and funding source pay for this request.\n" +
			"If you're unsure, ask whoever manages billing for this project.\n"
		const spendGuide = "https://developers.openai.com/api/docs/guides/spend-limits"
		var billingHelp string
		switch {
		case apierr.Code == "organization_spend_limit_exceeded":
			message = readableOrganizationSpendLimitMessage(root, output...)
			billingHelp = spendGuide
		case apierr.Code == "organization_usage_limit_exceeded":
			message = "Organization usage limit reached.\nCheck your organization's billing and usage limits."
		case apierr.Code == "credit_balance_exhausted":
			message = "The API reported no available credits.\n" + funding +
				"Select that organization and add credits only if that balance is depleted."
			billingHelp = "https://developers.openai.com/api/docs/guides/rate-limits#handle-a-429-after-sdk-retries"
		case apierr.Code == "billing_not_active":
			message = "The API reported inactive billing.\n" + funding +
				"Select that organization and review payment details."
			billingHelp = billingSupport
		case apierr.Code == "project_spend_limit_exceeded":
			message = "The API reported a project spend limit.\nCheck the affected project's billing and enforced spend limit."
			billingHelp = spendGuide
		case apierr.Code == "api_key_spend_limit_exceeded":
			message = "The API rejected the request.\nCheck the spending limit for this API key."
			billingHelp = spendGuide
		case quotaLimitError(apierr.Code, apierr.Type):
			message = "API usage or billing limit reached.\nCheck your project's billing and limits."
		case apiRetryStopped(apierr):
			message = "The API asked this client to stop retrying.\nCheck the request and your limits before submitting it again."
		default:
			message = "The API is limiting requests.\nWait before trying again."
		}
		if billingHelp != "" && fromOpenAIEndpoint(root, apierr) {
			message += "\n" + billingHelp
		}
	case http.StatusConflict:
		message = "The resource changed or is not ready.\nCheck its current status."
	case http.StatusRequestTimeout, http.StatusGatewayTimeout:
		message = "The request timed out.\n" + apiRetryGuidance(commandErrorContext(root, failure), apierr)
	case http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable:
		message = "The API is temporarily unavailable.\n" + apiRetryGuidance(commandErrorContext(root, failure), apierr)
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		message = "This API endpoint does not support this operation.\nCheck the API address and the operations it supports." +
			apiRecoveryStep(root, surface, output, "Endpoint settings", "--help --base-url")
	default:
		detail := "this error"
		if requestID != "" {
			detail = "the request ID below"
		} else if apierr.StatusCode > 0 {
			detail = "the HTTP status below"
		}
		message = "The API could not complete the request.\nContact the API provider with " + detail + "."
	}
	return message
}

func fromOpenAIEndpoint(root *cli.Command, apierr *openai.Error) bool {
	// A compatible provider or redirect may return the same billing codes.
	host := openAIBaseHost(root)
	if host == "" || apierr.Response == nil || apierr.Response.Request == nil {
		return false
	}
	req := apierr.Response.Request
	u := req.URL
	return u != nil && u.Scheme == "https" && u.User == nil && strings.HasPrefix(u.EscapedPath(), "/v1/") &&
		(req.Host == "" || strings.EqualFold(req.Host, u.Host)) &&
		(strings.EqualFold(u.Host, host) || strings.EqualFold(u.Host, host+":443"))
}

func missingResourceLookup(root, command *cli.Command, surface apiErrorSurface, output []io.Writer) string {
	resource := localcommands.ResourceName(command)
	if command.Name != "retrieve" && !(resource == "files" && command.Name == "get") {
		return ""
	}
	var target, topic string
	switch resource {
	case "files":
		target, topic = "file", "help files list"
	case "batches":
		target, topic = "batch", "help batches list"
	case "vector-stores":
		target, topic = "vector store", "help vector-stores list"
	case "admin:organization:projects":
		target, topic = "project", "help admin projects list"
	default:
		return ""
	}
	return "The API could not retrieve the " + target + ".\nCheck its ID against the items accessible with the same connection settings." +
		apiRecoveryStep(root, surface, output, "List options", topic)
}

func modelListRecoveryStep(root *cli.Command, surface apiErrorSurface, output []io.Writer) string {
	return "\nList accessible models with the same connection and project settings." +
		apiRecoveryStep(root, surface, output, "Model list options", "help models list")
}

func readableMissingModel(command *cli.Command) string {
	if declaredErrorFlag(command, "model") != "" {
		return "That model is unavailable or your project cannot access it. Check --model and project access."
	}
	return "That model is unavailable or your project cannot access it. Check the model and project access."
}

const legacyVideosRetirementNotice = "The legacy Videos API was retired on September 24, 2026.\nhttps://developers.openai.com/api/docs/deprecations"

func readableVideosListNotFound(apierr *openai.Error) string {
	request := apierr.Request
	// A redirect can move the request away from the documented OpenAI endpoint.
	if apierr.Response != nil && apierr.Response.Request != nil {
		request = apierr.Response.Request
	}
	if request != nil && request.Method == http.MethodGet && request.URL != nil {
		u := request.URL
		if u.Scheme == "https" && u.User == nil && u.EscapedPath() == "/v1/videos" &&
			(strings.EqualFold(u.Host, "api.openai.com") || strings.EqualFold(u.Host, "api.openai.com:443")) {
			return "Could not list videos.\n" + legacyVideosRetirementNotice
		}
	}
	return "Could not list videos at the configured endpoint."
}

func apiRetryStopped(apierr *openai.Error) bool {
	return apierr.Response != nil && apierr.Response.Header.Get("X-Should-Retry") == "false"
}

func apiRetryGuidance(command *cli.Command, apierr *openai.Error) string {
	if command != nil && command.Name == "complete" && localcommands.ResourceName(command) == "uploads" {
		return "The upload may already be complete.\nUse files list in the same project to check the name and size before uploading again."
	}
	request := apierr.Request
	if request == nil && apierr.Response != nil {
		request = apierr.Response.Request
	}
	if request != nil && (request.Method == http.MethodGet || request.Method == http.MethodHead || request.Method == http.MethodOptions) {
		if apiRetryStopped(apierr) {
			return "The API asked this client to stop retrying."
		}
		return "Try fetching the data again in a moment."
	}
	return "The API may have received the request.\nCheck its status before trying again."
}

func quotaLimitError(code, kind string) bool {
	for _, category := range []string{code, kind} {
		switch category {
		case "insufficient_quota", "billing_hard_limit_reached", "credit_balance_exhausted", "organization_spend_limit_exceeded", "project_spend_limit_exceeded", "organization_usage_limit_exceeded":
			return true
		}
	}
	return false
}

// Parameter names are untrusted API data. Match only paths declared by this
// exact command, and print only the matching locally defined flag name. Never
// display an arbitrary param, server message, rejected value, or remote choice.
func readableAPIArgumentMessage(apierr *openai.Error, command *cli.Command, output ...io.Writer) string {
	message := readableAPIArgumentSummary(apierr, command)
	if command == nil {
		return message + "\nCheck your arguments with --help."
	}
	pathToCommand := strings.TrimPrefix(command.FullName(), command.Root().Name+" ")
	return message + apiRecoveryStep(command, shellError, output, "Options and examples", "help "+pathToCommand)
}

func apiMissingRequiredInput(apierr *openai.Error) bool {
	return (apierr.StatusCode == http.StatusBadRequest || apierr.StatusCode == http.StatusUnprocessableEntity) &&
		clioutput.MissingInputCode(apierr.Code)
}

func missingStreamParameter(failure error, streamerr *ssestream.StreamError) (string, bool) {
	if streamerr != nil {
		if !gjson.ValidBytes(streamerr.Event.Data) {
			return "", false
		}
		return clioutput.MissingStreamInput(gjson.ParseBytes(streamerr.Event.Data))
	}
	var streamResult *streamResultError
	if errors.As(failure, &streamResult) && streamResult.MissingParameter != nil {
		return *streamResult.MissingParameter, true
	}
	return "", false
}

func readableMissingInput(flagName string) string {
	if flagName != "" {
		return "Add " + flagName + " with a value."
	}
	return "A required value is missing from the request."
}

func readableAPIArgumentSummary(apierr *openai.Error, command *cli.Command) string {
	flagName, path := clioutput.ParameterFlag(command, apierr.Param)
	message := "The API rejected the request."
	if flagName != "" {
		message = "The API rejected " + flagName + "."
	}
	switch apierr.Code {
	case "missing_required_parameter", "missing_required_argument":
		message = readableMissingInput(flagName)
	case "unknown_parameter", "unsupported_parameter":
		if flagName != "" {
			message = "This request does not support " + flagName + ". Remove it or choose a model that supports it."
		} else {
			message = "This request contains an unsupported parameter. Check the model and command's supported options."
		}
	case "context_length_exceeded":
		message = "The request is too long for this model. Shorten the input or conversation, or choose a model with a larger context window."
	case "model_not_found":
		message = readableMissingModel(command)
	case "content_policy_violation":
		message = "The API declined this request under its content policy. Review the input before trying again."
	case "invalid_type":
		message += " Check the value's type (for example, a number, text, or JSON object)."
	case "string_above_max_length", "array_above_max_length", "too_many_items":
		message += " Use a shorter value or fewer items."
	case "invalid_value", "invalid_enum_value", "unsupported_value", "value_error":
		message += " Choose a supported value."
	}
	if choices := readableParameterChoices(command, path); choices != "" && flagName != "" && apierr.Code != "unsupported_parameter" && apierr.Code != "unknown_parameter" {
		message += "\n" + flagName + ": " + choices
	}
	return message
}

func readableParameterChoices(command *cli.Command, path string) string {
	if command == nil || len(command.Lineage()) < 2 {
		return ""
	}
	// Keep choices scoped to API resources whose contract declares them. A
	// different model can impose additional restrictions, so these are guidance,
	// not a new client-side validation policy.
	switch localcommands.ResourceName(command) {
	case "embeddings":
		if path == "encoding_format" {
			return "float or base64."
		}
	case "audio:transcriptions":
		if path == "response_format" {
			return "json, text, srt, verbose_json, vtt, or diarized_json; model support varies."
		}
	case "audio:translations":
		if path == "response_format" {
			return "json, text, srt, verbose_json, or vtt; model support varies."
		}
	}
	return ""
}
