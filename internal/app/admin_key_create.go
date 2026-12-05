package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/admin"
	cliinput "github.com/openai/openai-cli/internal/input"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/urfave/cli/v3"
)

const adminKeyCreateOperation = "admin.admin-api-keys.create"

func configureAdminKeyCreate(root *cli.Command) {
	group := root.Command("admin:organization:admin-api-keys")
	if group == nil {
		return
	}
	if create := group.Command("create"); create != nil {
		create.Flags = append(create.Flags, &cli.StringFlag{
			Name:  "secret-output",
			Usage: "Save to a new private file or to redirected stdout with explicit JSON or JSONL. Required.",
		})
		create.Action = runAdminKeyCreate
	}
}

func isAdminKeyCreate(command *cli.Command) bool {
	return command != nil && command.Name == "create" && commands.ResourceName(command) == "admin:organization:admin-api-keys"
}

func runAdminKeyCreate(ctx context.Context, command *cli.Command) (failure error) {
	root := command.Root()
	stdout := root.Writer
	if stdout == nil {
		stdout = os.Stdout
	}
	path, format, err := adminKeyOutputSelection(command, stdout)
	if err != nil {
		return err
	}

	ctx, stop := clioutput.DownloadSignalContext(ctx)
	defer stop()
	if ctx.Err() != nil {
		return canceledAdminKeyCreate(ctx, "not_sent")
	}
	stdin := cliinput.NewBorrowedFileReader(ctx, os.Stdin)
	options, err := flagOptionsWithStdin(command, apiquery.NestedQueryFormatBrackets,
		apiquery.ArrayQueryFormatBrackets, ApplicationJSON, false, stdin)
	if ctx.Err() != nil {
		return canceledAdminKeyCreate(ctx, "not_sent")
	}
	if err != nil {
		var missingCredentials *admin.CredentialsError
		if errors.As(err, &missingCredentials) {
			return adminKeyError("credential_unavailable", "not_sent", "An Admin API key is required.",
				"Set OPENAI_ADMIN_KEY to an existing Admin API key.", 1)
		}
		return adminKeyError("request_input_invalid", "not_sent", "Could not prepare the Admin key request.",
			"Check the request input with openai admin admin-api-keys create --help.", 3)
	}

	writeOutput, closeOutput, err := prepareAdminKeyWriter(ctx, stdout)
	if err != nil {
		if ctx.Err() != nil {
			return canceledAdminKeyCreate(ctx, "not_sent")
		}
		return adminKeyError("output_unavailable", "not_sent", "Stdout is unavailable.",
			"Redirect stdout to a writable destination.", 1)
	}
	defer closeOutput()
	var file *adminKeySecretFile
	destination := adminKeyDestination{Kind: "stdout"}
	if path != "stdout" {
		file, err = reserveAdminKeySecretFile(path)
		if err != nil {
			message := "Could not reserve a new private file."
			if errors.Is(err, errAdminKeySecretCleanup) {
				message += " The CLI could not clean up the reserved file."
			}
			return adminKeyError("output_unavailable", "not_sent", message,
				"Choose an unused file name in a private directory you own.", 1)
		}
		destination = adminKeyDestination{Kind: "file", Path: &file.path}
	}

	var attempted bool
	var reservationFailure bool
	var response *http.Response
	var outgoing *http.Request
	if file != nil {
		defer func() {
			var operationFailure *adminKeyCreateError
			notSent := errors.As(failure, &operationFailure) && operationFailure.Outcome == "not_sent"
			if finishErr := file.finish(notSent); finishErr != nil && operationFailure != nil {
				operationFailure.Message += " The CLI could not clean up the reserved file."
			}
		}()
		if admin.ContainsCredential(command, file.path) {
			return adminKeyError("invalid_arguments", "not_sent", "The destination path contains a configured credential.",
				"Choose a private file path that does not contain credential values.", 3)
		}
	}
	if ctx.Err() != nil {
		return canceledAdminKeyCreate(ctx, "not_sent")
	}

	var body []byte
	options = append(options, option.WithResponseBodyInto(&body), option.WithResponseInto(&response),
		option.WithMiddleware(func(request *http.Request, next option.MiddlewareNext) (*http.Response, error) {
			if err := request.Context().Err(); err != nil {
				return nil, err
			}
			if file != nil {
				if _, err := file.verifyOpenFile(0); err != nil {
					reservationFailure = true
					return nil, err
				}
			}
			attempted, outgoing = true, request
			return next(request)
		}))
	client := openai.NewClient(GetDefaultRequestOptions(command)...)
	_, err = client.Admin.Organization.AdminAPIKeys.New(ctx, openai.AdminOrganizationAdminAPIKeyNewParams{}, options...)
	if reservationFailure {
		return adminKeyError("output_unavailable", "not_sent", "The private file changed before the request.",
			"Choose an unused file name in a private directory you own.", 1)
	}
	status := 0
	if response != nil {
		status = response.StatusCode
	}
	if err != nil || status < 200 || status >= 300 {
		return failedAdminKeyRequest(ctx, err, attempted, status)
	}

	var result struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(body, &result); err != nil || strings.TrimSpace(result.Value) == "" || strings.TrimSpace(result.ID) == "" {
		return adminKeyUnknown("invalid_response", "The API returned an incomplete Admin key response.", status)
	}
	// Compact the original response to preserve all fields, including ones the SDK may not know.
	var secret bytes.Buffer
	if err := json.Compact(&secret, body); err != nil {
		return adminKeyUnknown("invalid_response", "The API returned an invalid Admin key response.", status)
	}
	secret.WriteByte('\n')
	resourceIDs := []adminKeyResourceID{}
	if safeAdminKeyIdentifier(command, result.ID, "key_", result.Value) {
		resourceIDs = append(resourceIDs, adminKeyResourceID{Kind: "admin_api_key", ID: result.ID})
	}

	if file == nil {
		if err := writeOutput(secret.Bytes()); err != nil {
			return failedAdminKeyDelivery(ctx, "secret_delivery_failed", resourceIDs, destination, status)
		}
		return nil
	}
	pathContainsKey := strings.Contains(file.path, result.Value)
	if pathContainsKey {
		destination.Path = nil
	}
	if err := file.deliver(secret.Bytes()); err != nil {
		return failedAdminKeyDelivery(ctx, "secret_delivery_failed", resourceIDs, destination, status)
	}

	if pathContainsKey {
		return failedAdminKeyDelivery(ctx, "result_delivery_failed", resourceIDs, destination, status)
	}

	var requestID *string
	id := clioutput.APIRequestID(&openai.Error{Request: outgoing, Response: response})
	if safeAdminKeyIdentifier(command, id, "req_", result.Value) {
		requestID = &id
	}
	receipt := adminKeyReceiptResult{
		Kind: "secret_delivery", Operation: adminKeyCreateOperation, ResourceIDs: resourceIDs,
		RemoteOutcome: "succeeded", DeliveryOutcome: "succeeded", Destination: destination, RequestID: requestID,
	}
	if err := writeAdminKeyReceipt(writeOutput, format, receipt); err != nil {
		return failedAdminKeyDelivery(ctx, "result_delivery_failed", resourceIDs, destination, status)
	}
	return nil
}

func adminKeyOutputSelection(command *cli.Command, stdout io.Writer) (path, format string, err error) {
	root := command.Root()
	path = command.String("secret-output")
	if path == "" || command.Count("secret-output") != 1 {
		return "", "", adminKeyError("invalid_arguments", "not_sent", "Set --secret-output once to save the new Admin key.",
			"Use a new private file, or select stdout with an explicit JSON or JSONL format.", 3)
	}
	if path != "stdout" && admin.ContainsCredential(command, path) {
		return "", "", adminKeyError("invalid_arguments", "not_sent", "The destination path contains a configured credential.",
			"Choose a private file path that does not contain credential values.", 3)
	}
	if command.Args().Present() || root.Bool("raw-output") || root.String("transform") != "" || root.String("transform-error") != "" ||
		root.Bool("debug") || root.Bool(debugBodyFlag) || root.Bool(debugSSEFlag) || root.Bool(debugEventTimingFlag) ||
		root.IsSet(debugMaxBytesFlag) || root.IsSet(debugMaxEventsFlag) {
		return "", "", adminKeyError("invalid_arguments", "not_sent", "Admin key creation cannot use extra arguments, transforms, raw output, or debug options.",
			"Remove those arguments and try again.", 3)
	}
	format = strings.ToLower(root.String("format"))
	if !adminKeySafeFormat(format) || !adminKeySafeFormat(strings.ToLower(root.String("format-error"))) {
		return "", "", adminKeyError("unsupported_format", "not_sent", "Admin key creation supports text, JSON, and JSONL receipts and errors.",
			"Choose a supported format.", 3)
	}
	if path == "stdout" && (!root.IsSet("format") || (format != "json" && format != "jsonl") || isTerminal(stdout) || clihelp.IsTerminalFile(stdout)) {
		return "", "", adminKeyError("unsupported_format", "not_sent", "Secret stdout requires redirection and an explicit JSON or JSONL format.",
			"Redirect stdout or choose a new private file.", 3)
	}
	if file, ok := stdout.(*os.File); ok && path == "stdout" {
		if info, err := file.Stat(); err != nil || info.IsDir() || !terminal.IsWritableFile(file) {
			return "", "", adminKeyError("output_unavailable", "not_sent", "Stdout is unavailable.",
				"Redirect stdout to a writable destination or choose a new private file.", 1)
		}
	}
	return path, format, nil
}

func adminKeySafeFormat(format string) bool {
	switch format {
	case "", "auto", "text", "json", "jsonl":
		return true
	default:
		return false
	}
}

// Terminal and pipe writes can block after a signal. Use the private writer
// so the parent can cancel and report the outcome.
func prepareAdminKeyWriter(ctx context.Context, out io.Writer) (func([]byte) error, func(), error) {
	write := func(data []byte) error { return writeAdminKeyOutput(out, data) }
	closeOutput := func() {}
	file, ok := out.(*os.File)
	if !ok {
		return write, closeOutput, nil
	}
	info, err := file.Stat()
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 && !clihelp.IsTerminalFile(file) {
		return write, closeOutput, nil
	}
	executable, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	worker, err := terminal.NewOutput(terminal.DetachedOutputContext(ctx), executable, file)
	if err != nil {
		return nil, nil, err
	}
	return func(data []byte) error {
		_, err := worker.WriteContext(ctx, data)
		return err
	}, func() { _ = worker.Close() }, nil
}

func writeAdminKeyOutput(out io.Writer, data []byte) error {
	write := func(w io.Writer) error {
		n, err := w.Write(data)
		if err == nil && n != len(data) {
			return io.ErrShortWrite
		}
		return err
	}
	if out == os.Stdout {
		// Return the raw sink error so StreamToStdout disables SIGPIPE without swallowing EPIPE.
		return clioutput.StreamToStdout(func(file *os.File) error { return write(file) })
	}
	return write(out)
}

func failedAdminKeyRequest(ctx context.Context, err error, attempted bool, status int) *adminKeyCreateError {
	var network *net.OpError
	if !attempted || status == 0 && errors.As(err, &network) && network.Op == "dial" {
		if ctx.Err() != nil {
			return canceledAdminKeyCreate(ctx, "not_sent")
		}
		return adminKeyError("api_error", "not_sent", "Could not send the Admin key request.",
			"Check your connection, proxy, and --base-url setting.", 1)
	}
	// The API documents 404 as a lookup failure after creation. Only classify
	// known pre-write rejections as rejected.
	if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden {
		next := "Check the request and the organization before trying again."
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			next = "Check the Admin API key and its organization before trying again."
		}
		failure := adminKeyError("api_error", "rejected", fmt.Sprintf("The API rejected Admin key creation (HTTP %d).", status), next, 1)
		failure.HTTPStatus = &status
		return failure
	}
	if ctx.Err() != nil {
		failure := canceledAdminKeyCreate(ctx, "unknown")
		if status != 0 {
			failure.HTTPStatus = &status
		}
		return failure
	}
	return adminKeyUnknown("operation_outcome_unknown", "The CLI could not confirm whether the API created an Admin key.", status)
}

func safeAdminKeyIdentifier(command *cli.Command, id, prefix, secret string) bool {
	if !strings.HasPrefix(id, prefix) || len(id) <= len(prefix) || len(id) > 256 || strings.Contains(id, secret) || admin.ContainsCredential(command, id) {
		return false
	}
	for _, char := range id[len(prefix):] {
		if !(char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return false
		}
	}
	return true
}
