package app

import (
	"encoding/json"
	"errors"
	"io"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func commandErrorContext(root *cli.Command, failure error) *cli.Command {
	var contextual *commandError
	if errors.As(failure, &contextual) && contextual.command != nil {
		return contextual.command
	}
	return root
}

const spendRecoveryContext = "Keep the original API address, authentication, organization, and project options for any check."

// Response validation and conversion follow a successful SDK call. Keep
// that provenance separate from JSON errors raised while preparing a request.
type spendMutationResponseError struct{ cause error }

func (e *spendMutationResponseError) Error() string { return e.cause.Error() }
func (e *spendMutationResponseError) Unwrap() error { return e.cause }

// Generated mutation handlers present responses only after the SDK succeeds.
// This marker preserves that boundary without claiming the change persisted.
type spendMutationPresentationError struct{ cause error }

func (e *spendMutationPresentationError) Error() string { return e.cause.Error() }
func (e *spendMutationPresentationError) Unwrap() error { return e.cause }

func spendMutationPresentationFailure(err error, opts ShowJSONOpts) error {
	var responseFailure *spendMutationResponseError
	if !isSpendMutationResponse(opts) || errors.As(err, &responseFailure) {
		return err
	}
	return &spendMutationPresentationError{cause: err}
}

func spendMutationResponseFailure(err error, opts ShowJSONOpts) error {
	if !isSpendMutationResponse(opts) {
		return err
	}
	var syntaxError *json.SyntaxError
	var typeError *json.UnmarshalTypeError
	if errors.As(err, &syntaxError) || errors.As(err, &typeError) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return &spendMutationResponseError{cause: err}
	}
	return err
}

func isSpendMutationResponse(opts ShowJSONOpts) bool {
	return spendMutationResponseObject(opts) != ""
}

func spendMutationResponseObject(opts ShowJSONOpts) string {
	if opts.OutputKind != OutputResponse {
		return ""
	}
	switch opts.Operation {
	case "(resource) admin.organization.spend_limit > (method) update":
		return "organization.spend_limit"
	case "(resource) admin.organization.spend_limit > (method) delete":
		return "organization.spend_limit.deleted"
	case "(resource) admin.organization.projects.spend_limit > (method) update":
		return "project.spend_limit"
	case "(resource) admin.organization.projects.spend_limit > (method) delete":
		return "project.spend_limit.deleted"
	case "(resource) admin.organization.spend_alerts > (method) create",
		"(resource) admin.organization.spend_alerts > (method) update":
		return "organization.spend_alert"
	case "(resource) admin.organization.spend_alerts > (method) delete":
		return "organization.spend_alert.deleted"
	case "(resource) admin.organization.projects.spend_alerts > (method) create",
		"(resource) admin.organization.projects.spend_alerts > (method) update":
		return "project.spend_alert"
	case "(resource) admin.organization.projects.spend_alerts > (method) delete":
		return "project.spend_alert.deleted"
	case "(resource) admin.organization.projects.rate_limits > (method) update_rate_limit":
		return "project.rate_limit"
	default:
		return ""
	}
}

func validateSpendMutationResponse(value gjson.Result, opts ShowJSONOpts) error {
	expected := spendMutationResponseObject(opts)
	if expected == "" {
		return nil
	}
	if !gjson.Valid(value.Raw) {
		var raw json.RawMessage
		if err := json.Unmarshal([]byte(value.Raw), &raw); err != nil {
			return spendMutationResponseFailure(err, opts)
		}
	}
	if !value.IsObject() {
		return &spendMutationResponseError{cause: errors.New("The mutation response must contain an object.")}
	}
	objects := 0
	var canceled error
	value.ForEach(func(key, _ gjson.Result) bool {
		if canceled = opts.Context.Err(); canceled != nil {
			return false
		}
		if key.Str == "object" {
			objects++
		}
		return objects <= 1
	})
	if canceled != nil {
		return canceled
	}
	object := value.Get("object")
	if objects != 1 || object.Type != gjson.String || object.Str != expected {
		return &spendMutationResponseError{cause: errors.New("The mutation response has an unexpected object type.")}
	}
	return nil
}

// A status alone cannot establish configuration at an arbitrary API address.
// Recovery uses declared command metadata, never request URLs or response prose.
func readableSpendNotFoundMessage(root *cli.Command, failure error, output ...io.Writer) string {
	command := commandErrorContext(root, failure)
	help := func(topic string) string { return spendHelpCommand(root, topic, output) }
	message := ""
	switch localcommands.ResourceName(command) {
	case "admin:organization:spend-limit":
		if command.Name == "retrieve" || command.Name == "delete" {
			message = "The organization spend limit was not returned.\n" +
				"Check the API address and organization. The limit may not be configured.\n" +
				"Limit options: " + help("admin organization spend-limit update")
		}
	case "admin:organization:projects:spend-limit":
		if command.Name == "retrieve" || command.Name == "delete" {
			message = "The project or its spend limit could not be found.\n" +
				"Check the project ID and access first.\n" +
				"Project lookup: " + help("admin organization projects retrieve") + "\n" +
				"If the project exists, the limit may not be configured.\n" +
				"Limit options: " + help("admin organization projects spend-limit update")
		}
	case "admin:organization:spend-alerts", "admin:organization:projects:spend-alerts":
		if command.Name == "retrieve" || command.Name == "update" || command.Name == "delete" {
			path := "admin organization spend-alerts list"
			message = "The spend alert could not be found at this API address.\nCheck the alert ID against current organization alerts."
			if localcommands.ResourceName(command) == "admin:organization:projects:spend-alerts" {
				path = "admin organization projects spend-alerts list"
				message = "The project spend alert could not be found at this API address.\nCheck the project ID, access, and current project alerts."
			}
			message += "\nList options: " + help(path)
		}
	}
	if message != "" {
		message += "\n" + spendRecoveryContext
	}
	return message
}

func spendHelpCommand(root *cli.Command, topic string, output []io.Writer) string {
	return apiRecoveryInstruction(root, output, "help "+topic, "", "")
}

func readableOrganizationSpendLimitMessage(root *cli.Command, output ...io.Writer) string {
	return "The API reports an organization spend limit was reached.\n" +
		"Ask an organization owner to inspect that limit.\n" +
		"An admin API key is required for the OpenAI limit lookup.\n" +
		"Limit lookup: " + spendHelpCommand(root, "admin organization spend-limit retrieve", output) + "\n" +
		"Admin key setup: " + spendHelpCommand(root, "setup admin", output) + "\n" +
		spendRecoveryContext
}

func readableSpendMutationFailure(root, command *cli.Command, output ...io.Writer) string {
	return readableSpendMutationRecovery(root, command, false, output...)
}

func readableSpendMutationRecovery(root, command *cli.Command, presentationFailed bool, output ...io.Writer) string {
	path := ""
	change := "spend change"
	switch localcommands.ResourceName(command) {
	case "admin:organization:spend-limit":
		if command.Name == "update" || command.Name == "delete" {
			path = "admin organization spend-limit retrieve"
		}
	case "admin:organization:projects:spend-limit":
		if command.Name == "update" || command.Name == "delete" {
			path = "admin organization projects spend-limit retrieve"
		}
	case "admin:organization:spend-alerts", "admin:organization:projects:spend-alerts":
		prefix := "admin organization spend-alerts "
		if localcommands.ResourceName(command) == "admin:organization:projects:spend-alerts" {
			prefix = "admin organization projects spend-alerts "
		}
		switch command.Name {
		case "create":
			path = prefix + "list"
		case "update", "delete":
			path = prefix + "retrieve"
		}
	case "admin:organization:projects:rate-limits":
		if command.Name == "update-rate-limit" {
			path = "admin organization projects rate-limits list-rate-limits"
			change = "rate-limit change"
		}
	}
	if path == "" {
		return ""
	}
	message := "The API response did not confirm the " + change + ".\n" +
		"The API may have received the change.\n"
	if presentationFailed {
		message = "The API returned a response, but the CLI could not display it.\n" +
			"The change may have been applied.\n"
	}
	return message +
		"Check its current state before repeating the command.\n" +
		"Read options: " + spendHelpCommand(root, path, output) + "\n" +
		spendRecoveryContext
}
