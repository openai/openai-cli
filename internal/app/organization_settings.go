package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	localcommands "github.com/openai/openai-cli/internal/commands"
	clioutput "github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func runOrganizationSettingsRequest(ctx context.Context, command *cli.Command, method, path string, body map[string]any) error {
	opts, err := prepareAdminRead(command)
	if err != nil {
		return err
	}

	// The Go SDK's generic request method prefers a bearer/project credential.
	// Clear that input so the SDK selects the Admin API key and still respects
	// caller-supplied Authorization headers and the ordinary transport options.
	client := openai.NewClient(append(GetDefaultRequestOptions(command), option.WithAPIKey(""))...)
	var requestBody any
	if body != nil {
		requestBody = body
	}
	var response []byte
	if err := client.Execute(ctx, method, path, requestBody, &response, opts...); err != nil {
		return err
	}
	if !utf8.Valid(response) || !json.Valid(response) {
		return &localcommands.LocalError{Message: "The API returned invalid JSON for organization settings."}
	}
	return showAdminSettings(ctx, command, gjson.ParseBytes(response))
}

func runProjectServiceTierRequest(ctx context.Context, command *cli.Command, projectID string, update *openai.AdminOrganizationProjectServiceTierSettingUpdateParams) error {
	opts, err := prepareAdminRead(command)
	if err != nil {
		return err
	}
	client := openai.NewClient(GetDefaultRequestOptions(command)...)
	tiers := client.Admin.Organization.Projects.ServiceTierSettings
	var response []byte
	var res *http.Response
	opts = append(opts, option.WithResponseBodyInto(&response), option.WithResponseInto(&res))
	if update == nil {
		// Keep Admin credentials and the settings read on the requested project.
		opts = append(opts, option.WithHTTPClient(requestconfig.DiagnosticClient(command.Root())))
		_, err = tiers.Get(ctx, projectID, opts...)
	} else {
		opts = append(opts, requestconfig.ConfirmedMutationOptions(command, false)...)
		_, err = tiers.Update(ctx, projectID, *update, opts...)
	}
	if err != nil {
		return err
	}
	invalid := func(message string) error {
		if update != nil {
			message += " Retrieve the project settings before retrying the update."
		}
		return &localcommands.LocalError{Message: message}
	}
	if res == nil {
		return invalid("The project service tier API returned no response.")
	}
	if res.StatusCode != http.StatusOK {
		return invalid(fmt.Sprintf("The project service tier API returned HTTP %d. Expected HTTP 200.", res.StatusCode))
	}
	if !utf8.Valid(response) || !json.Valid(response) {
		return invalid("The API returned invalid JSON for project service tier settings.")
	}
	settings := gjson.ParseBytes(response)
	if !validProjectServiceTiers(settings, projectID, update) {
		return invalid("The project service tier response is incomplete or conflicts with the request.")
	}
	return showAdminSettings(ctx, command, settings)
}

// The SDK's raw body option bypasses decoding. Require unambiguous settings
// while allowing additional fields and future tier names.
func validProjectServiceTiers(settings gjson.Result, projectID string, update *openai.AdminOrganizationProjectServiceTierSettingUpdateParams) bool {
	if !settings.IsObject() {
		return false
	}
	var defaultTier string
	var enabled gjson.Result
	var hasObject, hasProject bool
	valid := true
	settings.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "default":
			valid = defaultTier == "" && strings.TrimSpace(value.Str) != "" &&
				(update == nil || update.Default == "" || value.Str == string(update.Default))
			defaultTier = value.Str
		case "enabled_tiers":
			valid = !enabled.Exists()
			enabled = value
		case "project_id":
			valid = !hasProject && value.Str == projectID
			hasProject = true
		case "object":
			valid = !hasObject && value.Str == "project.service_tier_settings"
			hasObject = true
		case "error":
			valid = false
		}
		return valid
	})
	if !valid || defaultTier == "" {
		return false
	}
	// An update can omit either field. Its response must still enable Fast
	// when Fast is the default. Reads must show the actual project settings.
	return enabledProjectTiersMatch(enabled, update, update != nil && defaultTier == "fast")
}

// Compare explicitly requested tiers as a set. A nil list omits the change,
// an empty list clears it, and "all" also enables future tiers.
func enabledProjectTiersMatch(value gjson.Result, update *openai.AdminOrganizationProjectServiceTierSettingUpdateParams, requireFast bool) bool {
	var list []openai.ProjectOptionalServiceTier
	if update != nil {
		if update.EnabledTiers.OfAll != "" {
			return value.Str == "all"
		}
		list = update.EnabledTiers.OfProjectOptionalServiceTierArray
	}
	if value.Str == "all" {
		return list == nil
	}
	if !value.IsArray() {
		return false
	}
	requested := make(map[string]bool)
	for _, tier := range list {
		requested[string(tier)] = false
	}
	valid := true
	hasFast := false
	value.ForEach(func(_, tier gjson.Result) bool {
		hasFast = hasFast || tier.Str == "fast"
		if list == nil {
			valid = strings.TrimSpace(tier.Str) != ""
		} else {
			_, valid = requested[tier.Str]
			requested[tier.Str] = true
		}
		return valid
	})
	for _, present := range requested {
		if !present {
			return false
		}
	}
	return valid && (!requireFast || hasFast)
}

func showAdminSettings(ctx context.Context, command *cli.Command, settings gjson.Result) error {
	root := command.Root()
	opts := ShowJSONOpts{
		Context: ctx, OutputKind: OutputResponse, Format: command.String("format"),
		ExplicitFormat: command.IsSet("format"), RawOutput: command.Bool("raw-output"),
		Transform: command.String("transform"), Stdout: root.Writer, Stderr: root.ErrWriter,
	}
	if isAuditLogStatus(command) {
		opts.Operation = auditLogStatusOperation
	}
	return ShowJSON(settings, opts)
}

const auditLogStatusOperation = "(resource) admin.organization.audit_logs > (method) status"

func isAuditLogStatus(command *cli.Command) bool {
	return command.Name == "status" && localcommands.ResourceName(command) == "admin:organization:audit-logs"
}

// The SDK handles HTTP errors. Do not interpret an interim or redirect body
// as the organization's current setting, even if it contains a boolean.
func requireAuditLogStatusOK(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	if err == nil && res != nil && res.StatusCode < http.StatusBadRequest && res.StatusCode != http.StatusOK {
		if res.Body != nil {
			_ = res.Body.Close()
		}
		return res, &localcommands.LocalError{Message: fmt.Sprintf("Expected HTTP 200 for audit log status, received HTTP %d.", res.StatusCode)}
	}
	return res, err
}

// Validate both generated and handwritten reads before a transform or output
// format can turn a missing or ambiguous setting into a successful result.
func showAuditLogStatus(value gjson.Result, opts ShowJSONOpts) (bool, error) {
	invalid := &localcommands.LocalError{Message: "The API did not return a valid audit log collection status."}
	if !utf8.ValidString(value.Raw) || !gjson.Valid(value.Raw) || !value.IsObject() ||
		limitsUniqueObjectContext(opts.Context, value) != nil || value.Get("error").Exists() ||
		value.Get("object").Str != "organization.audit_log_settings" {
		return true, invalid
	}
	var status string
	switch value.Get("enabled").Type {
	case gjson.True:
		status = "enabled"
	case gjson.False:
		status = "disabled"
	default:
		return true, invalid
	}
	if resolvedOutputFormat(opts) != "text" || opts.Transform != "" || opts.RawOutput {
		return false, nil
	}
	_, err := fmt.Fprintln(clioutput.Writer{Context: opts.Context, Sink: opts.Stdout}, status)
	return true, err
}
