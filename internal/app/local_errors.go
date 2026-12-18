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
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/auth"
	batchcommands "github.com/openai/openai-cli/internal/commands/batches"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/commands/models"
	"github.com/openai/openai-cli/internal/commands/vectorstores"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

const credentialWriteRecovery = "The API may have applied the credential write.\nCheck the key or service-account inventory before trying again."

// Local diagnostics can contain rejected values, file names, and credentialed
// URLs. Classify them into local prose; terminal escaping is not redaction.
func localErrorMessage(root *cli.Command, failure error, output ...io.Writer) string {
	return localErrorMessageForDisplay(root, failure, false, output...)
}

// Keep human recovery separate from existing machine fallback messages.
func readableLocalErrorMessage(root *cli.Command, failure error, output ...io.Writer) string {
	return localErrorMessageForDisplay(root, failure, true, output...)
}

func localErrorMessageForDisplay(root *cli.Command, failure error, human bool, output ...io.Writer) string {
	command := commandErrorContext(root, failure)
	var timeout net.Error
	var networkError *url.Error
	var connectionError *net.OpError
	var typeError *json.UnmarshalTypeError
	var syntaxError *json.SyntaxError
	var pathError *os.PathError
	var inputFailure *requestconfig.InputFileError
	var structuredInputFailure *requestflag.StructuredInputError
	var inputPolicyFailure *requestflag.InputPolicyError
	var stdinFailure *requestflag.StdinValueError
	var pagerFailure *clioutput.PagerError
	var imageFailure *images.SavingError
	var scalarFailure *requestconfig.MultipartScalarError
	var streamFailure *streamResultError
	var imageModelsFailure *images.ModelsError
	var projectAPIKeyUpdateFailure *projectAPIKeyUpdateError
	var voiceTypeFailure *audio.VoiceTypeError
	var helpTopicFailure *clihelp.UnknownTopicError
	var helpPagerFailure *clihelp.PagerError
	var debugCaptureFailure *debugCaptureOptionError
	var adminCredentialsFailure *admin.CredentialsError
	var adminSetupFailure *admin.SetupError
	var projectContextFailure *requestconfig.ProjectContextError
	var profileCommit interface {
		error
		CommittedProfileChange()
	}
	var utilityFailure *localcommands.LocalError
	var downloadFailure *clioutput.DownloadSaveError
	var receiptFailure *clioutput.ReceiptError
	var navigationFailure *listview.PaginationError
	var modelsListFailure *models.ListError
	var batchFailure *batchcommands.WorkflowError
	var duplicateFailure *vectorstores.DuplicateError
	var limitsFailure *limitsWorkflowFailure
	var finiteListFailure *clioutput.FiniteJSONListError
	var webhookFailure *webhooks.WorkflowError
	var webhookCanceled *webhooks.CreateCanceledError
	var jsonStorageFailure *readable.JSONStreamStorageError
	var spendResponseFailure *spendMutationResponseError
	var spendPresentationFailure *spendMutationPresentationError
	var credentialWriteResponseFailure *requestconfig.CredentialWriteResponseReadError
	credentialWriteResponseFailed := human && errors.As(failure, &credentialWriteResponseFailure)
	responseRecovery := ""
	if human && errors.As(failure, &spendResponseFailure) {
		responseRecovery = readableSpendMutationFailure(root, command, output...)
	} else if human && errors.As(failure, &spendPresentationFailure) {
		responseRecovery = readableSpendMutationRecovery(root, command, true, output...)
	}
	switch {
	case errors.Is(failure, requestconfig.ErrInvalidPipedInputBudget):
		return requestconfig.ErrInvalidPipedInputBudget.Error() + "."
	case errors.Is(failure, requestconfig.ErrPipedInputTooLarge):
		return "The piped request exceeds its byte limit. Reduce the input or set OPENAI_MAX_PIPED_INPUT_BYTES to a larger value."
	case errors.As(failure, &duplicateFailure):
		return duplicateFailure.Error()
	case errors.As(failure, &limitsFailure):
		return limitsFailure.Error()
	case errors.As(failure, &structuredInputFailure):
		return structuredInputFailure.Error()
	case errors.As(failure, &inputPolicyFailure):
		return inputPolicyFailure.Error()
	case errors.As(failure, &batchFailure):
		return batchFailure.Error()
	case errors.As(failure, &adminSetupFailure):
		return adminSetupFailure.Error()
	case errors.As(failure, &downloadFailure):
		return downloadFailure.Error()
	case errors.As(failure, &receiptFailure):
		return receiptFailure.Error()
	case errors.As(failure, &webhookCanceled):
		return webhookCanceled.Error()
	case errors.As(failure, &profileCommit):
		return profileCommit.Error()
	case errors.Is(failure, context.Canceled):
		if errors.As(failure, &imageFailure) && imageFailure.PreserveOnCancel() {
			return imageFailure.ReadableMessage(root, output...)
		}
		return "Request canceled."
	case errors.As(failure, &debugCaptureFailure):
		return debugCaptureFailure.Error()
	case errors.As(failure, &webhookFailure):
		return webhookFailure.Error()
	case errors.As(failure, &projectContextFailure):
		return projectContextFailure.Error()
	case errors.As(failure, &utilityFailure):
		return utilityFailure.Error()
	case errors.As(failure, &helpPagerFailure):
		return helpPagerFailure.Error()
	case credentialWriteResponseFailed && (credentialWriteResponseFailure.StatusCode == http.StatusUnauthorized ||
		credentialWriteResponseFailure.StatusCode == http.StatusForbidden):
		return fmt.Sprintf("The API rejected the credential write (HTTP %d).\nCheck your Admin API key and permissions.",
			credentialWriteResponseFailure.StatusCode)
	case errors.Is(failure, context.DeadlineExceeded), errors.As(failure, &timeout) && timeout.Timeout():
		if human && admin.IsCredentialWrite(command) {
			return "The request timed out.\n" + credentialWriteRecovery
		}
		return "The request timed out. The API may have received it; check its status before repeating it."
	case credentialWriteResponseFailed:
		return credentialWriteRecovery
	case errors.Is(failure, transformers.ErrInvalidKeyInventoryResponse):
		return "The API returned an invalid key inventory response.\nRetry this read command."
	case responseRecovery != "":
		return responseRecovery
	case errors.Is(failure, errInvalidResponseJSON):
		if human && command != nil && admin.IsCredentialWrite(command) {
			return credentialWriteRecovery
		}
		return errInvalidResponseJSON.Error()
	case errors.As(failure, &modelsListFailure):
		return modelsListFailure.Error()
	case errors.As(failure, &finiteListFailure):
		return finiteListFailure.Error()
	case errors.As(failure, &jsonStorageFailure):
		return jsonStorageFailure.Error()
	case errors.As(failure, &imageFailure):
		return imageFailure.ReadableMessage(root, output...)
	case errors.As(failure, &scalarFailure):
		return scalarFailure.Error()
	case errors.As(failure, &navigationFailure):
		if human && command != nil && command.Name == "list" && localcommands.ResourceName(command) == "files" && command.IsSet("limit") {
			if limit, _ := command.Value("limit").(int64); limit > 0 && limit < 10_000 {
				return navigationFailure.Error() + "\nTry a larger --limit per page. Use --max-items to cap the total."
			}
		}
		return navigationFailure.Error()
	case errors.As(failure, &streamFailure):
		return streamFailure.Message + "\nOutput may be incomplete."
	case errors.As(failure, &stdinFailure):
		message := "Could not apply piped input. Check the input's field names and value types."
		for _, flag := range parserErrorFlags(command) {
			if !slices.Contains(flag.Names(), stdinFailure.FlagName()) {
				continue
			}
			name := "--" + flag.Names()[0]
			if len(flag.Names()[0]) == 1 {
				name = "-" + flag.Names()[0]
			}
			message = "Invalid piped input for " + name + "."
			if expected := parserFlagTypeDescription(flag); expected != "" {
				message += " Expected " + expected + "."
			}
			break
		}
		return parserErrorGuidance(command, message, output...)
	case errors.As(failure, &typeError):
		return "Could not decode JSON: a value has an unexpected type."
	case errors.As(failure, &syntaxError):
		return "Could not decode JSON: invalid JSON syntax."
	case errors.As(failure, &pagerFailure):
		return "The output pager failed. Check PAGER or use --format text to display the result without a pager."
	case errors.As(failure, &imageModelsFailure):
		return imageModelsFailure.ReadableMessage(root, output...)
	case errors.As(failure, &projectAPIKeyUpdateFailure):
		return projectAPIKeyUpdateFailure.Error()
	case errors.As(failure, &voiceTypeFailure):
		return voiceTypeFailure.Error()
	case errors.As(failure, &helpTopicFailure):
		return clihelp.RecoveryAt(helpTopicFailure.Parent, helpTopicFailure.Topic, helpTopicFailure.Remaining, true, output...)
	case errors.As(failure, &adminCredentialsFailure):
		return adminCredentialsFailure.ReadableMessage(root, output...)
	case errors.As(failure, &inputFailure), errors.As(failure, &pathError):
		if inputFailure != nil {
			return inputFileErrorMessage(root, failure, clihelp.TerminalErrorOutput(output))
		}
		switch {
		case errors.Is(pathError, os.ErrNotExist):
			return "A local file could not be found. Check your file arguments and @file references."
		case errors.Is(pathError, os.ErrPermission):
			return "A local file could not be accessed. Check its permissions and your file arguments."
		default:
			return "A local file could not be read or written. Check your file arguments and permissions."
		}
	}
	if missing := missingRequiredInputMessage(command, failure); missing != "" {
		return parserErrorGuidance(command, missing, output...)
	}
	for err := failure; err != nil; err = errors.Unwrap(err) {
		if message := knownLocalError(command, err.Error(), output...); message != "" {
			return message
		}
	}
	// Transport wrappers can contain a vetted local configuration error, such
	// as the mTLS proxy restriction. Keep that guidance before this fallback.
	if human && (errors.As(failure, &networkError) || errors.As(failure, &connectionError) || errors.Is(failure, io.ErrUnexpectedEOF)) {
		if admin.IsCredentialWrite(command) && (!errors.As(failure, &connectionError) || connectionError.Op != "dial") {
			return credentialWriteRecovery
		}
		if message := readableSpendMutationFailure(root, command, output...); message != "" {
			return message
		}
	}
	if errors.As(failure, &networkError) || errors.As(failure, &connectionError) {
		return "Could not connect to the API. Check your connection, proxy, and --base-url setting."
	}
	var writeFailure *clioutput.WriteError
	if human && errors.As(failure, &writeFailure) {
		return "Could not write command output. Check your terminal, output file, or receiving command."
	}
	// The usage buffer is deliberately not a fallback: it repeats raw values.
	if len(output) != 0 {
		const unknown = "The CLI could not identify why this command failed."
		if clihelp.TerminalErrorOutput(output) {
			return unknown + " " + clihelp.OptionHelp(command, output) + " If the problem continues, report the command name and CLI version at https://github.com/openai/openai-cli/issues."
		}
		return parserErrorGuidance(command, unknown, output...) +
			"\nIf the problem continues, report the command name and CLI version at https://github.com/openai/openai-cli/issues."
	}
	// Structured output keeps its existing fallback payload.
	return "The command could not be completed. Check your arguments with --help."
}

// A rejected global flag can stop parsing before dispatch. Skip declared
// flag values in the normalized arguments so a value cannot select doctor.
func prepareDoctorDiagnostic(root *cli.Command, args []string, failure error) {
	doctor := root.Command("doctor")
	command := commandErrorContext(root, failure)
	if doctor == nil || (command != root && command != doctor) {
		return
	}
	if command == root {
		i := 1
		for ; i < len(args); i++ {
			arg := strings.TrimSpace(args[i])
			if arg == "--" {
				i++
				break
			}
			if !strings.HasPrefix(arg, "-") {
				break
			}
			name, _, assigned := strings.Cut(strings.TrimLeft(arg, "-"), "=")
			flag, ok := declaredErrorFlagDefinition(root, name).(cli.DocGenerationFlag)
			if !ok {
				return
			}
			if flag.TakesValue() && !assigned {
				i++
			}
		}
		if i >= len(args) || root.Command(args[i]) != doctor {
			return
		}
		root.Metadata["doctor-diagnostic"] = true
	}
	// The parser may never have reached a credential option. In that case
	// omit the executable path rather than retaining or re-parsing its value.
	for _, arg := range args {
		name, _, _ := strings.Cut(strings.TrimSpace(arg), "=")
		if !strings.HasPrefix(name, "-") {
			continue
		}
		switch strings.TrimLeft(name, "-") {
		case "api-key", "admin-api-key", "webhook-secret", "header", "H", "base-url":
			root.Metadata["doctor-omit-error-path"] = true
			return
		}
	}
}

func isDoctorDiagnostic(command *cli.Command) bool {
	return command != nil && (command == command.Root().Command("doctor") || command.Metadata["doctor-diagnostic"] == true)
}

func knownLocalError(command *cli.Command, message string, output ...io.Writer) string {
	switch message {
	case "PowerShell uses normal Tab completion. Type openai images generate and press Enter to open the image picker.":
		return "PowerShell uses normal Tab completion. Type " + clihelp.SuggestedCommand(command, output, "openai images generate") + " and press Enter to open the image picker."
	case "mTLS client certificate and key files must be configured together",
		"mTLS requires an explicit HTTPS base URL",
		"mTLS client certificate and key must be a valid matching PEM pair",
		"mTLS requires the default HTTP transport to be an *http.Transport",
		"mTLS does not support HTTPS proxies",
		"mTLS client certificate file does not exist", "mTLS client key file does not exist",
		"mTLS client certificate file is not readable", "mTLS client key file is not readable",
		"could not read mTLS client certificate file", "could not read mTLS client key file",
		"cannot follow HTTP 307 redirect: streamed multipart uploads are not replayable",
		"cannot follow HTTP 308 redirect: streamed multipart uploads are not replayable",
		"stdin has already been read by another parameter; it can only be read once",
		"multiple request parameters use stdin; select only one stdin consumer",
		"--request-file requires one JSON or YAML object",
		"cannot read --request-file input",
		"--request-file - and a request parameter both use stdin",
		"use a regular --request-file when a request parameter reads stdin",
		"invalid request parameters in --request-file",
		"to read a field from stdin, use a named --request-file and pass the field explicitly with @-",
		"cannot read from stdin: stdin is already being used for the request body",
		"cannot read from stdin: stdin was already consumed by piped YAML/JSON input",
		"Setup help takes no additional arguments.",
		"Permission help takes no additional arguments.",
		"Use either a positional upload path or --file, not both.",
		"The upload path must not be empty.",
		"--suggestions-double-tab requires --suggestions",
		"--suggestions-only requires --suggestions and cannot include --picker",
		"--suggestions-click requires --suggestions",
		"click insertion currently supports zsh with a local Kitty adapter",
		"--suggestions-adapter cannot be combined with a shell argument or completion options",
		"the supported suggestion adapter is kitty",
		"command insertion options cannot be combined with persistent picker setup",
		"command insertion currently supports Bash 4.3+, zsh, and fish; PowerShell requires a separate shell integration",
		"a command name is required for suggestion integration",
		"suggestion integration requires a simple command name on PATH",
		"COMPLETION_STYLE must be set to 'bash', 'zsh', 'pwsh', or 'fish'",
		"COMPLETION_STYLE must be set to 'bash', 'zsh', 'pwsh', 'fish'":
		return message
	}
	for _, source := range []string{"OPENAI_BASE_URL", "--base-url"} {
		if message == source+requestconfig.BaseURLHTTPSRequired || message == source+requestconfig.BaseURLHostRequired {
			return message + "."
		}
		if tail, ok := afterQuotedValue(message, source+" "); ok && tail == " is missing a scheme (expected http:// or https://)" {
			return source + " must start with http:// or https://."
		}
	}
	if tail, ok := afterQuotedValue(message, "invalid OPENAI_UNTRUSTED_STDIN value "); ok && tail == ": expected a boolean" {
		return "OPENAI_UNTRUSTED_STDIN: expected a boolean (true or false)."
	}
	if tail, ok := afterQuotedValue(message, "file input "); ok {
		const guidance = " from piped YAML/JSON is disabled when OPENAI_UNTRUSTED_STDIN is enabled; provide --"
		if rest, ok := strings.CutPrefix(tail, guidance); ok {
			if name, ok := strings.CutSuffix(rest, " explicitly"); ok {
				if flag := declaredErrorFlag(command, name); flag != "" {
					return "File input from piped YAML/JSON is disabled when OPENAI_UNTRUSTED_STDIN is enabled; provide " + flag + " explicitly."
				}
			}
		}
	}
	if rest, ok := strings.CutPrefix(message, "header "); ok {
		index, reason, found := strings.Cut(rest, ": ")
		n, err := strconv.Atoi(index)
		if found && err == nil && n > 0 {
			switch reason {
			case "expected 'Name: Value'", "name must not be empty", "invalid character in name", "invalid control character in value":
				return fmt.Sprintf("header %d: %s", n, reason)
			}
		}
	}
	if tail, ok := afterQuotedValue(message, "invalid value "); ok {
		if rest, ok := strings.CutPrefix(tail, " for flag -"); ok {
			name, reason, found := strings.Cut(rest, ": ")
			if flag := declaredErrorFlag(command, name); found && flag != "" {
				if flag == "--request-file" && reason == "can't duplicate this flag" {
					return parserErrorGuidance(command, "Specify --request-file only once.", output...)
				}
				if flag == "--base-url" && (reason == flag+requestconfig.BaseURLHTTPSRequired || reason == flag+requestconfig.BaseURLHostRequired) {
					return parserErrorGuidance(command, reason+".", output...)
				}
				if flag == "--format" && isDoctorDiagnostic(command) {
					return auth.DoctorFormatGuidance
				}
				if flag == "--format" || flag == "--format-error" {
					return "Invalid output format. Choose one of: " + strings.Join(OutputFormats, ", ") + "."
				}
				if base, ok := strings.CutSuffix(name, "-structured"); ok && declaredErrorFlag(command, base) != "" {
					if strings.HasPrefix(reason, "invalid structured value for --"+name+": ") {
						return parserErrorGuidance(command, "Invalid value for "+flag+". Expected valid JSON or YAML.", output...)
					}
					if reason == "cannot combine --"+base+" with --"+name {
						return parserErrorGuidance(command, "Use either --"+base+" or "+flag+", not both.", output...)
					}
					if reason == "set --"+name+" before nested --"+base+" flags" {
						return parserErrorGuidance(command, "Set "+flag+" before nested --"+base+" flags.", output...)
					}
				} else if declaredErrorFlag(command, name+"-structured") != "" && reason == "cannot combine --"+name+" with --"+name+"-structured" {
					return parserErrorGuidance(command, "Use either "+flag+" or --"+name+"-structured, not both.", output...)
				}
				if base, _, ok := strings.Cut(name, "."); ok && declaredErrorFlag(command, base) != "" && reason == "cannot combine --"+name+" with a non-structured --"+base+" value" {
					return parserErrorGuidance(command, "Use --"+base+"-structured with nested "+flag+".", output...)
				}
				if reason == "cannot combine --"+name+" with nested --"+name+" flags" && declaredErrorFlag(command, name+"-structured") != "" {
					return parserErrorGuidance(command, "Use --"+name+"-structured before nested --"+name+" flags.", output...)
				}
				message := "Invalid value for " + flag + "."
				if expected := parserFlagExpectedType(command, name); expected != "" {
					return parserErrorGuidance(command, message+" Expected "+expected+".", output...)
				}
				return parserErrorFallback(command, message, output...)
			}
		}
	}
	if rest, ok := strings.CutPrefix(message, "flag needs an argument: "); ok {
		if flag := declaredErrorFlag(command, strings.TrimLeft(rest, "-")); flag != "" {
			return parserErrorGuidance(command, "Add a value for "+flag+".", output...)
		}
	}
	// Required flag names originate in declarations, but verify them before
	// emitting any part of this otherwise untyped diagnostic.
	firstLine, _, _ := strings.Cut(message, "\n")
	for _, prefix := range []string{"Required flag ", "Required flags "} {
		if rest, ok := strings.CutPrefix(firstLine, prefix); ok {
			quoted, err := strconv.QuotedPrefix(rest)
			if err != nil || rest[len(quoted):] != " not set" {
				continue
			}
			names, _ := strconv.Unquote(quoted)
			if missing := missingOptionsMessage(command, strings.Split(names, ", ")); missing != "" {
				return parserErrorGuidance(command, missing, output...)
			}
			return ""
		}
	}
	switch {
	case strings.HasPrefix(message, "Unexpected extra arguments: "):
		return parserErrorFallback(command, "Unexpected extra arguments.", output...)
	case strings.HasPrefix(message, "no shell provided for completion command. available shells are "):
		return "Choose a shell for completion: " + clihelp.SuggestedCommand(command, output, "openai @completion bash") + " (or fish, pwsh, zsh)."
	case strings.HasPrefix(message, "unknown shell ") && strings.Contains(message, ", available shells are "):
		return "Unsupported completion shell. Choose bash, fish, pwsh, or zsh: " + clihelp.SuggestedCommand(command, output, "openai @completion zsh") + "."
	case message == "format must be one of: "+strings.Join(OutputFormats, ", "),
		strings.HasPrefix(message, "Invalid format: ") && strings.HasSuffix(message, ", valid formats are: "+strings.Join(OutputFormats, ", ")):
		return "Invalid output format. Choose one of: " + strings.Join(OutputFormats, ", ") + "."
	case strings.HasPrefix(message, "flag provided but not defined: -"):
		name := strings.TrimPrefix(message, "flag provided but not defined: -")
		message := "An option is not recognized."
		if clihelp.TerminalErrorOutput(output) {
			message = "Unknown option."
		}
		if flag := unavailableParserFlag(command, name); flag != "" {
			message = "The " + flag + " option is not available for this command."
		}
		if suggestion := suggestParserFlag(command, name); suggestion != "" {
			return parserErrorGuidance(command, message+" Try "+suggestion+" instead.", output...)
		}
		return parserErrorFallback(command, message, output...)
	case strings.HasPrefix(message, "No help topic for '"):
		return clihelp.RecoveryMessage(command, output...)
	case strings.HasPrefix(message, "Unknown help topic "):
		return "Unknown help topic. Run " + clihelp.SuggestedCommand(command, output, "openai help") + " to see commands."
	case message == "invalid piped data: expected one YAML or JSON document":
		return "Could not parse piped input as YAML or JSON. Check the input's syntax."
	case message == "cannot merge flags with a non-object request body", message == "form-encoded requests require an object":
		return "The request body must be a JSON or YAML object. Check the piped input and request flags."
	case message == "unsupported body for application/octet-stream":
		return "The request body is not supported for this binary endpoint. Check the command's input options with --help."
	}
	return ""
}

// A specific correction is sufficient in a terminal. Redirected diagnostics retain their help reference.
func parserErrorGuidance(command *cli.Command, message string, output ...io.Writer) string {
	if clihelp.TerminalErrorOutput(output) {
		return message
	}
	return parserErrorFallback(command, message, output...)
}

func parserErrorFallback(command *cli.Command, message string, output ...io.Writer) string {
	if isDoctorDiagnostic(command) {
		root := command.Root()
		var help string
		if root.Metadata["doctor-omit-error-path"] != true {
			help = auth.DoctorHelpCommand(context.Background(), root)
		}
		if help == "" {
			return message + " Use the same executable with doctor --help."
		}
		return message + "\nOptions and examples: " + clihelp.SuggestedCommandPath(command, output, help)
	}
	if clihelp.TerminalErrorOutput(output) {
		return message + " " + clihelp.OptionHelp(command, output)
	}
	invocation := "openai"
	if command != nil {
		invocation = clihelp.DisplayInvocation(command.Root())
		if path := command.Path(); len(path) > 1 {
			invocation += " " + strings.Join(path[1:], " ")
		}
	}
	run := clihelp.SuggestedCommandPath(command, output, invocation+" --help")
	return message + "\nOptions and examples: " + run
}

// These flags match the parser's current scope, including inherited flags and
// alias shadowing. Do not suggest a local flag from an ancestor command.
func parserErrorFlags(command *cli.Command) []cli.Flag {
	if command == nil {
		return nil
	}
	visible := command.VisibleFlags()
	inherited := command.VisiblePersistentFlags()
	eligible := append(slices.Clone(visible), inherited...)
	// InnerFlag is a valid parser declaration without cli.VisibleFlag. Follow
	// its actual outer declarations, excluding hidden and unrelated chains.
	visibleOuter := func(flag cli.Flag) bool {
		seen := map[cli.Flag]bool{}
		for flag != nil {
			if visible, ok := flag.(cli.VisibleFlag); ok && !visible.IsVisible() {
				return false
			}
			if slices.Contains(eligible, flag) {
				return true
			}
			if seen[flag] || !slices.Contains(command.Flags, flag) {
				return false
			}
			inner, ok := flag.(requestflag.HasOuterFlag)
			if !ok {
				return false
			}
			seen[flag] = true
			flag = inner.GetOuterFlag()
		}
		return false
	}
	var flags []cli.Flag
	// Local declaration order decides which declaration owns a shared alias.
	for _, flag := range command.Flags {
		if visibleOuter(flag) {
			flags = append(flags, flag)
		}
	}
	// Preserve any framework-visible flags outside the ordinary flag slice.
	for _, flag := range append(visible, inherited...) {
		if !slices.Contains(flags, flag) {
			flags = append(flags, flag)
		}
	}
	return flags
}

func parserFlagExpectedType(command *cli.Command, name string) string {
	flag := declaredErrorFlagDefinition(command, name)
	if flag != nil && slices.Contains(parserErrorFlags(command), flag) {
		return parserFlagTypeDescription(flag)
	}
	return ""
}

func parserFlagTypeDescription(flag cli.Flag) string {
	if documented, ok := flag.(cli.DocGenerationFlag); ok {
		switch documented.TypeName() {
		case "int", "uint":
			return "an integer, such as 1"
		case "float":
			return "a number, such as 0.5"
		case "bool", "boolean":
			return "a boolean (true or false)"
		case "duration":
			return "a duration, such as 1s"
		}
	}
	return ""
}

func suggestParserFlag(command *cli.Command, provided string) string {
	// Diagnostics are untrusted. Compare a plain flag name only, then emit the
	// canonical name from its declaration. Never copy the rejected input.
	for _, character := range provided {
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' ||
			character >= '0' && character <= '9' || character == '-' || character == '_' || character == '.') {
			return ""
		}
	}
	if len(provided) < 2 {
		return ""
	}
	provided = strings.ToLower(provided)
	suggestion := ""
	for _, flag := range parserErrorFlags(command) {
		names := flag.Names()
		for _, name := range names {
			if !clihelp.WithinOneEdit(strings.ToLower(name), provided) {
				continue
			}
			canonical := "--" + names[0]
			if len(names[0]) == 1 {
				canonical = "-" + names[0]
			}
			if suggestion != "" && suggestion != canonical {
				return ""
			}
			suggestion = canonical
			break
		}
	}
	return suggestion
}

func afterQuotedValue(message, prefix string) (string, bool) {
	rest, ok := strings.CutPrefix(message, prefix)
	if !ok {
		return "", false
	}
	quoted, err := strconv.QuotedPrefix(rest)
	if err != nil {
		return "", false
	}
	return rest[len(quoted):], true
}

func declaredErrorFlag(command *cli.Command, name string) string {
	if flag := declaredErrorFlagDefinition(command, name); flag != nil {
		names := flag.Names()
		prefix := "--"
		if len(names[0]) == 1 {
			prefix = "-"
		}
		return prefix + names[0]
	}
	return ""
}

// Keep the existing declaration-name lookup. Type guidance additionally
// requires the same declaration to belong to the eligible parser scope.
func declaredErrorFlagDefinition(command *cli.Command, name string) cli.Flag {
	if command == nil {
		return nil
	}
	for _, ancestor := range command.Lineage() {
		for _, flag := range ancestor.Flags {
			names := flag.Names()
			for _, candidate := range names {
				if candidate == name {
					return flag
				}
			}
		}
	}
	return nil
}
