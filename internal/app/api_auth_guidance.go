package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4"
	"github.com/urfave/cli/v3"
)

const apiAuthenticationKeyURL = "https://platform.openai.com/settings/organization/api-keys"
const apiAuthenticationIPAllowlistURL = "https://developers.openai.com/api/docs/guides/ip-allowlist"

// Recovery topics contain only local, fixed arguments. Never copy request overrides
// into a new shell command, even for read-only diagnostics.
func apiRecoveryStep(root *cli.Command, surface apiErrorSurface, output []io.Writer, label, topic string) string {
	if surface == workspaceError {
		return ""
	}
	prefix := label + ": "
	return "\n" + apiRecoveryInstruction(root, output, topic, prefix, prefix)
}

func apiRecoveryInstruction(command *cli.Command, output []io.Writer, topic, prefix, manualPrefix string) string {
	native := clihelp.RecoveryInvocation(command.Root(), terminal.ParentShell(context.Background()))
	if native == "" {
		return manualPrefix + "use the same executable with " + topic + "."
	}
	step := prefix + clihelp.SuggestedCommandPath(command, output, native+" "+topic)
	if native == "go run ./cmd/openai" {
		step += "\nRun this command from the CLI repository root."
	}
	return step
}

// Human guidance names configuration sources, never their values. The existing
// presenter retains status, request IDs, structured data and error identity.
func readableAPIAuthenticationMessage(root *cli.Command, failure error, apierr *openai.Error, surface apiErrorSurface, output ...io.Writer) string {
	if apierr == nil || apierr.StatusCode != http.StatusUnauthorized {
		return ""
	}
	admin := apiAuthenticationAdminCommand(root, failure)
	flag, variable, label := "api-key", "OPENAI_API_KEY", "API key"
	if admin {
		flag, variable, label = "admin-api-key", "OPENAI_ADMIN_KEY", "admin API key"
	}
	custom := apiAuthenticationCustomBase(root)
	if apierr.Code == "ip_not_authorized" {
		lines := []string{"The server rejected this request under an IP access rule.",
			"Next: ask an administrator to check your outbound IP in the allowlist."}
		if !custom {
			lines = append(lines, "IP allowlist: "+apiAuthenticationIPAllowlistURL)
		}
		return strings.Join(lines, "\n")
	}
	if message := readablePermissionRecovery(root, failure, apierr, surface, output...); message != "" {
		return message
	}
	credential, override := apiAuthenticationCredentialSource(root, flag, variable, label)
	emptyFlag := root.IsSet(flag) && root.Count(flag) > 0 && root.String(flag) == ""
	setupGuidance := func(prefix string) string {
		return apiRecoveryInstruction(root, output, keySetupTopic(admin), prefix, "For key setup, ")
	}
	if custom {
		message := "Authentication failed for the custom API address.\n" + credential
		switch {
		case override:
			return message + "\nCorrect or remove this Authorization override."
		case emptyFlag:
			return message + "\nRemove the empty --" + flag + " override."
		default:
			if surface == workspaceError && apiAuthenticationKeyPresent(root, flag, variable) {
				return "The API endpoint denied access.\nCheck this endpoint's credentials."
			}
			return message + "\nSet the credential required by this API endpoint.\n" + setupGuidance("Key setup: ")
		}
	}
	switch {
	case override:
		return credential + "\nCorrect or remove this Authorization override."
	case emptyFlag:
		message := "The --" + flag + " override is empty."
		if os.Getenv(variable) != "" {
			return message + "\nRemove the empty option to use " + variable + "."
		}
		return message + "\nRemove the empty option. " + setupGuidance("For help setting "+variable+", run:\n  ")
	case !apiAuthenticationKeyPresent(root, flag, variable):
		return "No " + label + " is configured.\n" + setupGuidance("Run this guide to set "+variable+".\n  ")
	}
	message := "OpenAI could not authenticate this request."
	action := "Check the"
	if apierr.Code == "invalid_api_key" {
		message = "OpenAI rejected the " + label + "."
		action = "Replace the"
	}
	// A flag value distinct from the environment proves that the flag supplied
	// the credential. Identical values cannot establish which source was used.
	source := variable
	if root.IsSet(flag) {
		if root.String(flag) != os.Getenv(variable) {
			source = "--" + flag
		} else {
			source += " or the --" + flag + " override"
		}
	}
	if admin {
		return message + "\nAsk an organization owner to check the admin API key supplied by " + source + "."
	}
	if surface == workspaceError {
		if source == "--"+flag {
			return message + "\n" + action + " value of " + source + " and reopen."
		}
		if apierr.Code == "invalid_api_key" {
			return "OpenAI didn't accept this API key.\nReopen with a valid project key."
		}
		return "Couldn't sign in to OpenAI.\nReopen with your project API key."
	}
	return message + "\n" + action + " API key supplied by " + source + "."
}

// Recognize the API's permission message without echoing its prose or unknown
// scope names. Status alone does not establish why authentication failed.
func readableAPIAccessPermissionMessage(root *cli.Command, failure error, apierr *openai.Error) string {
	if apierr == nil || apierr.StatusCode != http.StatusUnauthorized && apierr.StatusCode != http.StatusForbidden {
		return ""
	}
	const prefix = "You have insufficient permissions for this operation."
	audio := missingAPIPermission(apierr, "api.model.audio.request")
	var scopes string
	if apierr.Message != prefix {
		rest, ok := strings.CutPrefix(apierr.Message, prefix+" Missing scopes: ")
		if !ok {
			return ""
		}
		scopes, _, ok = strings.Cut(rest, ". Check that ")
		if !ok {
			scopes, ok = strings.CutSuffix(rest, ".")
			if !ok && !audio {
				return ""
			}
		}
	}
	read, write := false, false
	for scope := range strings.SplitSeq(scopes, ", ") {
		switch scope {
		case "api.webhooks.read":
			read = true
		case "api.webhooks.write":
			write = true
		}
	}
	lines := []string{"The server denied this operation because required permissions are missing."}
	if read {
		lines = append(lines, "Missing permission: api.webhooks.read.")
	}
	if write {
		lines = append(lines, "Missing permission: api.webhooks.write.")
	}
	if audio {
		lines = append(lines, "Missing permission: api.model.audio.request.")
	}
	admin := apiAuthenticationAdminCommand(root, failure)
	flag, variable, label := "api-key", "OPENAI_API_KEY", "API key"
	if admin {
		flag, variable, label = "admin-api-key", "OPENAI_ADMIN_KEY", "admin API key"
	}
	credential, override := apiAuthenticationCredentialSource(root, flag, variable, label)
	switch {
	case apiAuthenticationCustomBase(root):
		lines = append(lines, "Next: check this credential's permissions and your role for this API endpoint.")
	case override:
		lines = append(lines, "Next: check the overridden credential's permissions and your organization and project roles.", credential)
	case admin:
		lines = append(lines, "Next: ask an organization owner to check this admin key's permissions and your role.")
	default:
		next := "Next: check this key's access and your organization and project roles."
		if audio {
			next = "Next: check Model capabilities > Audio > Request for this key and verify your project role."
		}
		lines = append(lines, next,
			"API keys: "+apiAuthenticationKeyURL,
			"Select the intended project before checking this key.")
		if read || write {
			lines = append(lines, "Read only may omit webhook permissions.",
				"Restricted may not offer a Webhooks permission.",
				"All grants broader permissions within your organization and project roles. Select it only deliberately.")
		}
	}
	return strings.Join(lines, "\n")
}

func apiAuthenticationAdminCommand(root *cli.Command, failure error) bool {
	var contextual *commandError
	var command *cli.Command
	if errors.As(failure, &contextual) {
		command = contextual.command
	}
	if command == nil {
		command, _, _ = parsedOutputCommand(root)
	}
	return isAdminAPICommand(command)
}

func isAdminAPICommand(command *cli.Command) bool {
	if command == nil {
		return false
	}
	if isCostReportCommand(command) {
		return true
	}
	// Task shortcuts retain their canonical resource on the promoted ancestor.
	// Their handwritten descendants can be several levels below that ancestor.
	root := command.Root()
	for _, ancestor := range command.Lineage() {
		if strings.HasPrefix(localcommands.ResourceName(ancestor), "admin:") ||
			(ancestor != root && (ancestor.Name == "admin" || strings.HasPrefix(ancestor.Name, "admin:"))) {
			return true
		}
	}
	return false
}

func isCostReportCommand(command *cli.Command) bool {
	return command != nil && command.Name == "report" && localcommands.ResourceName(command) == "costs"
}

func keySetupTopic(admin bool) string {
	if admin {
		return "help setup admin"
	}
	return "help setup"
}

func apiAuthenticationKeyPresent(root *cli.Command, flag, variable string) bool {
	if root.IsSet(flag) {
		return root.String(flag) != ""
	}
	return os.Getenv(variable) != ""
}

func apiAuthenticationCredentialSource(root *cli.Command, flag, variable, label string) (string, bool) {
	for _, header := range root.StringSlice("header") {
		if colon := strings.IndexByte(header, ':'); colon >= 0 && strings.EqualFold(header[:colon], "Authorization") {
			return "An Authorization override from --header controls authentication.", true
		}
	}
	// Environment headers precede GetDefaultRequestOptions. Its nonempty key
	// for this endpoint replaces their Authorization header; an empty key does
	// not. Inspect names only, matching the SDK's environment header parser.
	if !root.IsSet(flag) || root.String(flag) == "" {
		for line := range strings.SplitSeq(os.Getenv("OPENAI_CUSTOM_HEADERS"), "\n") {
			if colon := strings.IndexByte(line, ':'); colon >= 0 && strings.EqualFold(strings.TrimSpace(line[:colon]), "Authorization") {
				return "An Authorization header from OPENAI_CUSTOM_HEADERS controls authentication.", true
			}
		}
	}
	if root.IsSet(flag) && root.Count(flag) > 0 && root.String(flag) == "" {
		return "The --" + flag + " override is empty; it disables the " + variable + " key.", false
	}
	if !apiAuthenticationKeyPresent(root, flag, variable) {
		return "No " + label + " is configured.\nCredential settings: --" + flag + " / " + variable + ".", false
	}
	if root.IsSet(flag) {
		if os.Getenv(variable) == "" {
			return "Credential source: --" + flag + ".\nIt takes precedence over " + variable + ".", false
		}
		// PostParse calls Set for environment values too. Count cannot prove
		// whether a nonempty value came from a flag or its environment source.
		return "An " + label + " is configured through --" + flag + " or " + variable + ".\n" +
			"An explicit --" + flag + " takes precedence.", false
	}
	return "Credential source: " + variable + ". An explicit --" + flag + " takes precedence.", false
}

func apiAuthenticationCustomBase(root *cli.Command) bool {
	return openAIBaseHost(root) == ""
}

// openAIBaseHost returns the effective host for a known OpenAI API endpoint.
func openAIBaseHost(root *cli.Command) string {
	base := root.String("base-url")
	if base == "" {
		base = os.Getenv("OPENAI_BASE_URL")
	}
	if base == "" {
		return "api.openai.com"
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" ||
		parsed.Port() != "" && parsed.Port() != "443" || parsed.Path != "/v1" && parsed.Path != "/v1/" {
		return ""
	}
	// These API hosts are declared by the current SDK's endpoint options.
	host := strings.ToLower(parsed.Hostname())
	switch host {
	case "api.openai.com", "us.api.openai.com", "eu.api.openai.com", "ae.api.openai.com", "mtls.api.openai.com":
		return host
	}
	return ""
}
