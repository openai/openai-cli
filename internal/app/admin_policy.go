package app

import (
	"io"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands/admin"
	"github.com/openai/openai-go/v3/option"
	"github.com/urfave/cli/v3"
)

func registerAdminWorkflows(root *cli.Command) admin.Options {
	policy := admin.Options{
		DefaultRequestOptions: GetDefaultRequestOptions,
		TextOutput: func(root *cli.Command) bool {
			return resolvedOutputFormat(ShowJSONOpts{Format: root.String("format")}) == "text" && errorOutputFormat(root) == "text"
		},
		IsTerminal:         isTerminal,
		DiagnosticsAllowed: commandAllowsOutputDiagnostics,
		PrepareKeyCreate: func(cmd *cli.Command, stdin io.Reader, observe ...func([]byte)) ([]option.RequestOption, error) {
			return flagOptionsWithStdin(cmd, apiquery.NestedQueryFormatBrackets,
				apiquery.ArrayQueryFormatBrackets, ApplicationJSON, false, stdin, observe...)
		},
		DebugRequested: func(root *cli.Command) bool {
			return root.Bool("debug") || root.Bool(debugBodyFlag) || root.Bool(debugSSEFlag) || root.Bool(debugEventTimingFlag) ||
				root.IsSet(debugMaxBytesFlag) || root.IsSet(debugMaxEventsFlag)
		},
	}
	admin.RegisterSetup(root, policy)
	admin.RegisterProjectSetup(root, policy)
	admin.ConfigureCredentials(root)
	admin.RegisterAdminKeyCreate(root, policy)
	admin.RegisterAdminKeyCleanup(root, policy)
	return policy
}

func sanitizeAdminKeyCreateError(root *cli.Command, failure error) error {
	command := commandErrorContext(root, failure)
	if command == root {
		command, _, _ = parsedOutputCommand(root)
	}
	if admin.IsProtectedKeyCreate(command) {
		return admin.SanitizeAdminKeyCreateError(command, failure)
	}
	return failure
}
