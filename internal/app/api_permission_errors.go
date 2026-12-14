package app

import (
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"unicode"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-go/v4"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var permissionScopeName = regexp.MustCompile(`^[a-z][a-z0-9_]*(?:\.[a-z][a-z0-9_]*)*$`)

func readablePermissionRecovery(root *cli.Command, failure error, apierr *openai.Error, surface apiErrorSurface, output ...io.Writer) string {
	if apierr.StatusCode == http.StatusUnauthorized && apierr.Code == "invalid_api_key" {
		return ""
	}
	message := readableAPIAccessPermissionMessage(root, failure, apierr)
	if files := readableAPIPermissionMessage(failure, apierr); files != "" {
		if strings.Contains(message, "Missing permission: ") {
			message += "\n" + files
		} else {
			message = files
		}
	}
	if message == "" {
		if apierr.StatusCode != http.StatusForbidden && apierr.Code != "insufficient_permissions" && apierr.Code != "missing_scope" {
			return ""
		}
		message = "The API denied access to this resource.\nCheck your key's permissions and its project access."
		if isCostReportCommand(commandErrorContext(root, failure)) {
			message = "The API denied access to organization costs.\nCheck that your admin credential can read costs for the selected organization."
		}
	}
	return message + apiRecoveryStep(root, surface, output, "Permission checks", "help permissions")
}

// Interpret only the API's explicit missing-scope diagnostic. Never display its
// prose or use it to change request, retry, authentication, or exit behavior.
func missingAPIPermission(apierr *openai.Error, want string) bool {
	if apierr.StatusCode != http.StatusUnauthorized && apierr.StatusCode != http.StatusForbidden {
		return false
	}
	const prefix = "You have insufficient permissions for this operation. Missing scopes: "
	scopes, ok := strings.CutPrefix(apierr.Message, prefix)
	if !ok || !strings.Contains(scopes, want) {
		return false
	}
	// The SDK can populate Message while partially decoding malformed JSON.
	if raw := apierr.RawJSON(); raw != "" && !gjson.Valid(raw) {
		return false
	}
	if strings.ContainsFunc(apierr.Message, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	scopes, _, hasProse := strings.Cut(scopes, ". ")
	if !hasProse {
		scopes = strings.TrimSuffix(scopes, ".")
	}
	found := false
	for scope := range strings.SplitSeq(scopes, ", ") {
		if !permissionScopeName.MatchString(scope) {
			return false
		}
		found = found || scope == want
	}
	return found
}

func readableAPIPermissionMessage(failure error, apierr *openai.Error) string {
	if !missingAPIPermission(apierr, "api.files.write") {
		return ""
	}
	message := "The API denied this request."
	var contextual *commandError
	if errors.As(failure, &contextual) && contextual.command != nil && localcommands.ResourceName(contextual.command) == "files" {
		switch contextual.command.Name {
		case "upload", "create":
			message = "File upload was denied."
		}
	}
	return message + "\nThe API reports missing permission: api.files.write." +
		"\nCheck the key used by this command and its project." +
		"\nFor OpenAI, edit that key at https://platform.openai.com/api-keys." +
		"\nEnable Files Write; Batch Write also grants this permission." +
		"\nIf access remains denied, ask a project owner to check your role." +
		"\nCorrect access before retrying the failed operation."
}
