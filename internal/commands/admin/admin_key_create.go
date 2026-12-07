package admin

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

	"github.com/openai/openai-cli/internal/clihelp"
	clioutput "github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func (creation keyCreation) run(ctx context.Context, command *cli.Command, policy Options) (failure error) {
	stdout := keyOutputWriter(command.Root())
	credentials := requestconfig.ConfiguredCredentials(command.Root(), os.LookupEnv)
	path, format, err := creation.outputSelection(command, stdout, policy, credentials)
	if err != nil {
		return err
	}

	keyless := false
	options, err := creation.prepareRequest(ctx, command, policy, func(body []byte) {
		keyless = creation.resource == serviceAccountsResource && gjson.GetBytes(body, "create_service_account_only").Type == gjson.True
	})
	if err != nil {
		return err
	}
	if keyless && path != "" {
		return creation.failure("invalid_arguments", "not_sent", "A keyless service account has no secret to save.",
			"Omit --secret-output when creating a service account without a key.", 3)
	}
	if !keyless && path == "" {
		return creation.missingDestination()
	}

	ctx, stop := clioutput.DownloadSignalContext(ctx)
	defer stop()
	writeOutput, closeOutput, err := prepareAdminKeyWriter(ctx, stdout)
	if err != nil {
		if ctx.Err() != nil {
			return creation.canceled(ctx, "not_sent")
		}
		return creation.failure("output_unavailable", "not_sent", "Stdout is unavailable.",
			"Redirect stdout to a writable destination.", 1)
	}
	defer closeOutput()
	var file *adminKeySecretFile
	destination := adminKeyDestination{Kind: "stdout"}
	if !keyless && path != "stdout" {
		file, err = reserveAdminKeySecretFile(path)
		if err != nil {
			message := "Could not reserve a new private file."
			if errors.Is(err, errAdminKeySecretCleanup) {
				message += " The CLI could not clean up the reserved file."
			}
			return creation.failure("output_unavailable", "not_sent", message,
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
		if containsConfiguredAdminCredential(file.path, credentials) {
			return creation.failure("invalid_arguments", "not_sent", "The destination path contains a configured credential.",
				"Choose a private file path that does not contain credential values.", 3)
		}
	}
	if ctx.Err() != nil {
		return creation.canceled(ctx, "not_sent")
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
	client := openai.NewClient(policy.DefaultRequestOptions(command)...)
	err = creation.send(ctx, command, client, options)
	if reservationFailure {
		return creation.failure("output_unavailable", "not_sent", "The private file changed before the request.",
			"Choose an unused file name in a private directory you own.", 1)
	}
	status := 0
	if response != nil {
		status = response.StatusCode
	}
	if err != nil || status < 200 || status >= 300 {
		return creation.failedRequest(ctx, err, attempted, status)
	}

	type issuedKey struct {
		ID    string `json:"id"`
		Value string `json:"value"`
	}
	var result struct {
		issuedKey
		Role   string     `json:"role"`
		APIKey *issuedKey `json:"api_key"`
	}
	if err := json.Unmarshal(body, &result); err != nil || strings.TrimSpace(result.ID) == "" {
		return creation.unknown("invalid_response", "The API returned an incomplete creation response.", status)
	}
	if keyless {
		// On a terminal, never render an unexpected secret from a keyless response.
		if result.APIKey != nil || result.Value != "" {
			return creation.unknown("invalid_response", "The API unexpectedly returned a key for a keyless service account.", status)
		}
		// A missing field also decodes to a nil pointer. Only an explicit null
		// and role none confirm that the account has no initial key.
		if result.Role != "none" || gjson.GetBytes(body, "api_key").Raw != "null" {
			return creation.unknown("invalid_response", "The CLI could not confirm that the service account was created without a key.", status)
		}
		message := "Created service account"
		if safeAdminKeyIdentifier(credentials, result.ID, "sa_", "") || safeAdminKeyIdentifier(credentials, result.ID, "user_", "") ||
			safeAdminKeyIdentifier(credentials, result.ID, "svc_acct_", "") {
			message += " " + result.ID
		}
		if err := writeOutput([]byte(message + " without an API key.\n")); err != nil {
			return creation.failure("result_delivery_failed", "succeeded", "The CLI could not print the service account receipt.", creation.recovery, 1)
		}
		return nil
	}
	key := &result.issuedKey
	if creation.resource == serviceAccountsResource {
		key = result.APIKey
	}
	if key == nil || strings.TrimSpace(key.Value) == "" || strings.TrimSpace(key.ID) == "" {
		return creation.unknown("invalid_response", "The API returned an incomplete key response.", status)
	}
	// Compact the original response to preserve all fields, including ones the SDK may not know.
	var secret bytes.Buffer
	if err := json.Compact(&secret, body); err != nil {
		return creation.unknown("invalid_response", "The API returned an invalid key response.", status)
	}
	secret.WriteByte('\n')
	resourceIDs := []adminKeyResourceID{}
	if safeAdminKeyIdentifier(credentials, key.ID, "key_", key.Value) {
		resourceIDs = append(resourceIDs, adminKeyResourceID{Kind: creation.keyKind, ID: key.ID})
	}

	if file == nil {
		if err := writeOutput(secret.Bytes()); err != nil {
			return creation.failedDelivery(ctx, "secret_delivery_failed", resourceIDs, destination, status)
		}
		return nil
	}
	pathContainsKey := strings.Contains(file.path, key.Value)
	if pathContainsKey {
		destination.Path = nil
	}
	if err := file.deliver(secret.Bytes()); err != nil {
		return creation.failedDelivery(ctx, "secret_delivery_failed", resourceIDs, destination, status)
	}

	if pathContainsKey {
		return creation.failedDelivery(ctx, "result_delivery_failed", resourceIDs, destination, status)
	}

	var requestID *string
	id := clioutput.APIRequestID(&openai.Error{Request: outgoing, Response: response})
	if safeAdminKeyIdentifier(credentials, id, "req_", key.Value) {
		requestID = &id
	}
	receipt := adminKeyReceiptResult{
		Kind: "secret_delivery", Operation: creation.operation, ResourceIDs: resourceIDs,
		RemoteOutcome: "succeeded", DeliveryOutcome: "succeeded", Destination: destination, RequestID: requestID,
	}
	if err := creation.writeReceipt(writeOutput, format, receipt); err != nil {
		return creation.failedDelivery(ctx, "result_delivery_failed", resourceIDs, destination, status)
	}
	return nil
}

func (creation keyCreation) outputSelection(command *cli.Command, stdout io.Writer, policy Options, credentials []string) (path, format string, err error) {
	root := command.Root()
	path = command.String("secret-output")
	// The merged request determines whether the service account needs a key.
	mayBeKeyless := creation.resource == serviceAccountsResource && !command.IsSet("secret-output")
	if !mayBeKeyless && (path == "" || command.Count("secret-output") != 1) {
		return "", "", creation.missingDestination()
	}
	if path != "stdout" && containsConfiguredAdminCredential(path, credentials) {
		return "", "", creation.failure("invalid_arguments", "not_sent", "The destination path contains a configured credential.",
			"Choose a private file path that does not contain credential values.", 3)
	}
	if !creation.bindPath(command) || root.Bool("raw-output") || root.String("transform") != "" || root.String("transform-error") != "" ||
		policy.DebugRequested(root) {
		return "", "", creation.failure("invalid_arguments", "not_sent", "Key creation cannot use extra arguments, transforms, raw output, or debug options.",
			"Remove those arguments and try again.", 3)
	}
	format = strings.ToLower(root.String("format"))
	if !adminKeySafeFormat(format) || !adminKeySafeFormat(strings.ToLower(root.String("format-error"))) {
		return "", "", creation.failure("unsupported_format", "not_sent", "Key creation supports text, JSON, and JSONL receipts and errors.",
			"Choose a supported format.", 3)
	}
	if path == "stdout" && (!root.IsSet("format") || (format != "json" && format != "jsonl") || policy.IsTerminal(stdout) || clihelp.IsTerminalFile(stdout)) {
		return "", "", creation.failure("unsupported_format", "not_sent", "Secret stdout requires redirection and an explicit JSON or JSONL format.",
			"Redirect stdout or choose a new private file.", 3)
	}
	if file, ok := stdout.(*os.File); ok && path == "stdout" {
		if info, err := file.Stat(); err != nil || info.IsDir() || !terminal.IsWritableFile(file) {
			return "", "", creation.failure("output_unavailable", "not_sent", "Stdout is unavailable.",
				"Redirect stdout to a writable destination or choose a new private file.", 1)
		}
	}
	return path, format, nil
}

func (creation keyCreation) missingDestination() error {
	return creation.failure("invalid_arguments", "not_sent", "Set --secret-output once to save the new "+creation.label+".",
		"Use a new private file, or select stdout with an explicit JSON or JSONL format.", 3)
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

func (creation keyCreation) failedRequest(ctx context.Context, err error, attempted bool, status int) *adminKeyCreateError {
	resource, request := creation.label, "key"
	if creation.resource == serviceAccountsResource {
		resource, request = "service account", "service account"
	}
	var network *net.OpError
	if !attempted || status == 0 && errors.As(err, &network) && network.Op == "dial" {
		if ctx.Err() != nil {
			return creation.canceled(ctx, "not_sent")
		}
		return creation.failure("api_error", "not_sent", "Could not send the "+request+" request.",
			"Check your connection, proxy, and --base-url setting.", 1)
	}
	// The API documents 404 as a lookup failure after creation. Only classify
	// known pre-write rejections as rejected.
	if status == http.StatusBadRequest || status == http.StatusUnauthorized || status == http.StatusForbidden {
		next := "Check the request and the organization before trying again."
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			next = "Check the Admin API key and its organization before trying again."
		}
		failure := creation.failure("api_error", "rejected", fmt.Sprintf("The API rejected %s creation (HTTP %d).", resource, status), next, 1)
		failure.HTTPStatus = &status
		return failure
	}
	if ctx.Err() != nil {
		failure := creation.canceled(ctx, "unknown")
		if status != 0 {
			failure.HTTPStatus = &status
		}
		return failure
	}
	if creation.resource == serviceAccountsResource {
		return creation.unknown("operation_outcome_unknown", "The CLI could not confirm whether the API created the service account.", status)
	}
	return creation.unknown("operation_outcome_unknown", "The CLI could not confirm whether the API created a key.", status)
}

func safeAdminKeyIdentifier(credentials []string, id, prefix, secret string) bool {
	if !strings.HasPrefix(id, prefix) || len(id) <= len(prefix) || len(id) > 256 || (secret != "" && strings.Contains(id, secret)) || containsConfiguredAdminCredential(id, credentials) {
		return false
	}
	for _, char := range id[len(prefix):] {
		if !(char >= 'A' && char <= 'Z' || char >= 'a' && char <= 'z' || char >= '0' && char <= '9' || char == '_' || char == '-') {
			return false
		}
	}
	return true
}
