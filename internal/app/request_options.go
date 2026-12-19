package app

import (
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-cli/internal/commands/audio"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// ValidateBaseURL forwards scheme validation for the generated runtime bridge.
func ValidateBaseURL(value, source string) error {
	return requestconfig.ValidateBaseURL(value, source)
}

// GetDefaultRequestOptions keeps feature middleware composition with its current owner.
func GetDefaultRequestOptions(cmd *cli.Command) []option.RequestOption {
	opts := requestconfig.DefaultOptions(cmd, Version, audio.CaptureText, captureSaveReceiptPolicy(cmd), webhooks.CaptureTestRequest)
	if apiAuthenticationCustomBase(cmd.Root()) {
		opts = append(opts, option.WithMiddleware(requestconfig.GatewayErrorEnvelope))
	}
	if isAuditLogStatus(cmd) {
		opts = append(opts, option.WithHTTPClient(requestconfig.DiagnosticClient(cmd.Root())), option.WithMiddleware(requireAuditLogStatusOK))
	}
	if cmd.Metadata[listPagerMetadata] == true || cmd.Metadata[singleResponsePageMetadata] == true {
		opts = append(opts, option.WithMiddleware(registeredListRequest))
	}
	if isDestructiveCommand(cmd) && interactiveDestruction(cmd) {
		opts = append(opts, requestconfig.ConfirmedMutationOptions(cmd, admin.IsCredentialWrite(cmd))...)
		opts = append(opts, option.WithMiddleware(confirmDestructiveRequest(cmd)))
	} else if admin.IsProtectedKeyCreate(cmd) {
		opts = append(opts, requestconfig.ConfirmedMutationOptions(cmd, true)...)
	} else if admin.IsCredentialWrite(cmd) {
		opts = append(opts, requestconfig.CredentialWriteOptions(cmd)...)
	} else if admin.IsOrgProjectCreate(cmd) {
		opts = append(opts, requestconfig.ConfirmedMutationOptions(cmd, false)...)
	} else if (cmd.Name == "create" && commands.ResourceName(cmd) == "admin:organization:projects") ||
		(cmd.Name == "complete" && commands.ResourceName(cmd) == "uploads") {
		// A failed response can still finalize the upload. Replaying completion
		// can replace the first failure with an "already completed" error.
		opts = append(opts, requestconfig.SingleAttemptOptions(cmd)...)
	}
	return append(opts, agentsRequestOptions(cmd)...)
}
