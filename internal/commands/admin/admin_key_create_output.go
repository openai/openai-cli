package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/urfave/cli/v3"
)

type adminKeyResourceID struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type adminKeyDestination struct {
	Kind string  `json:"kind"`
	Path *string `json:"path"`
}

type adminKeyReceiptResult struct {
	Kind            string               `json:"kind"`
	Operation       string               `json:"operation"`
	Profile         *struct{}            `json:"profile"`
	ResourceIDs     []adminKeyResourceID `json:"resource_ids"`
	RemoteOutcome   string               `json:"remote_outcome"`
	DeliveryOutcome string               `json:"delivery_outcome"`
	Destination     adminKeyDestination  `json:"destination"`
	RequestID       *string              `json:"request_id"`
}

type adminKeyFailureResult struct {
	Profile         *struct{}            `json:"profile"`
	ResourceIDs     []adminKeyResourceID `json:"resource_ids"`
	LocalOutcome    *string              `json:"local_outcome"`
	DeliveryOutcome string               `json:"delivery_outcome"`
	Destination     adminKeyDestination  `json:"destination"`
}

type adminKeyCreateError struct {
	SchemaVersion int                    `json:"schema_version"`
	Command       string                 `json:"command"`
	Message       string                 `json:"message"`
	Code          string                 `json:"code"`
	Operation     string                 `json:"operation"`
	Outcome       string                 `json:"outcome"`
	HTTPStatus    *int                   `json:"http_status"`
	Targets       []struct{}             `json:"targets"`
	NextStep      string                 `json:"next_step"`
	Result        *adminKeyFailureResult `json:"result"`
	exitCode      int
}

func (err *adminKeyCreateError) Error() string { return err.Message }
func (err *adminKeyCreateError) ExitCode() int { return err.exitCode }

func (creation keyCreation) failure(code, outcome, message, next string, exit int) *adminKeyCreateError {
	return &adminKeyCreateError{
		SchemaVersion: 1, Command: creation.operation, Operation: creation.operation,
		Targets: []struct{}{}, Code: code, Outcome: outcome, Message: message, NextStep: next, exitCode: exit,
	}
}

func (creation keyCreation) unknown(code, message string, status int) *adminKeyCreateError {
	failure := creation.failure(code, "unknown", message, creation.recovery, 1)
	if status != 0 {
		failure.HTTPStatus = &status
	}
	return failure
}

func (creation keyCreation) canceled(ctx context.Context, outcome string) *adminKeyCreateError {
	exit := 1
	var signal interface{ SignalExitCode() int }
	if errors.As(context.Cause(ctx), &signal) {
		exit = signal.SignalExitCode()
	}
	code, message := "operation_canceled", creation.actionLabel()+" was canceled before the request was sent."
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		code, message = "operation_timed_out", creation.actionLabel()+" timed out before the request was sent."
	}
	if outcome == "unknown" {
		return creation.failure(code, outcome, creation.unknownMessage(), creation.recovery, exit)
	}
	return creation.failure(code, outcome, message, "Start a new request when ready.", exit)
}

func (creation keyCreation) failedDelivery(ctx context.Context, code string, ids []adminKeyResourceID, destination adminKeyDestination, status int) *adminKeyCreateError {
	delivery := "failed"
	message := "The API created an Admin key, but the CLI could not deliver the secret."
	next := "Check the destination and list Admin keys. Delete the new key if you cannot recover its value."
	if creation.resource != adminKeysResource {
		message = "The API created a service account key, but the CLI could not deliver the secret."
		next = "Check the destination. " + creation.recovery + " Revoke the new key if you cannot recover it."
	} else if len(ids) > 0 {
		id := ids[0].ID
		next = "Check the destination. Inspect the key with openai admin admin-api-keys retrieve --key-id " + id +
			". If you cannot recover it, run openai admin admin-api-keys delete --key-id " + id + "."
	}
	if code == "result_delivery_failed" {
		delivery = "succeeded"
		message = "The CLI saved the " + creation.label + " to the private file, but could not print the receipt."
		next = "Use the private file you selected. A new key is unnecessary."
	}
	failure := creation.postCreateFailure(ctx, code, message, next, status)
	failure.Result = &adminKeyFailureResult{ResourceIDs: ids, DeliveryOutcome: delivery, Destination: destination}
	return failure
}

// A signal during delivery cannot undo the remote write. Keep the confirmed
// outcome and use the bounded cancellation diagnostic even for keyless receipts.
func (creation keyCreation) postCreateFailure(ctx context.Context, code, message, next string, status int) *adminKeyCreateError {
	failure := creation.failure(code, "succeeded", message, next, 1)
	failure.HTTPStatus = &status
	if ctx.Err() != nil {
		canceled := creation.canceled(ctx, "succeeded")
		failure.Code, failure.exitCode = canceled.Code, canceled.exitCode
	}
	return failure
}

func (creation keyCreation) writeReceipt(write func([]byte) error, format string, result adminKeyReceiptResult) error {
	if format == "json" || format == "jsonl" {
		body, err := json.Marshal(struct {
			SchemaVersion int                   `json:"schema_version"`
			Command       string                `json:"command"`
			Result        adminKeyReceiptResult `json:"result"`
		}{1, result.Operation, result})
		if err != nil {
			return err
		}
		return write(append(body, '\n'))
	}
	info := "Saved " + creation.label
	if len(result.ResourceIDs) > 0 {
		info += " " + result.ResourceIDs[0].ID
	}
	return write(fmt.Appendf(nil, "%s to %q.\n", info, *result.Destination.Path))
}

// ShowAdminKeyCreateError renders only the sanitized key creation diagnostic.
func ShowAdminKeyCreateError(root *cli.Command, failure error, out io.Writer) (bool, error) {
	var operationFailure *adminKeyCreateError
	if !errors.As(failure, &operationFailure) {
		return false, nil
	}
	return true, showAdminKeyCreateError(root, operationFailure, out)
}

func showAdminKeyCreateError(root *cli.Command, failure *adminKeyCreateError, out io.Writer) error {
	if failure.Code != "operation_canceled" && failure.Code != "operation_timed_out" {
		return renderAdminKeyCreateError(root, failure, out)
	}
	// The recipient can combine stderr and stdout on the pipe that blocked
	// delivery. Bound the cancellation diagnostic and avoid a second write.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	write, closeOutput, err := prepareAdminKeyWriter(ctx, out)
	if err != nil {
		return nil
	}
	defer closeOutput()
	var diagnostic bytes.Buffer
	if err := renderAdminKeyCreateError(root, failure, &diagnostic); err == nil {
		_ = write(diagnostic.Bytes())
	}
	return nil
}

func renderAdminKeyCreateError(root *cli.Command, failure *adminKeyCreateError, out io.Writer) error {
	format := strings.ToLower(root.String("format-error"))
	if !root.IsSet("format-error") {
		format = strings.ToLower(root.String("format"))
	}
	if format == "json" || format == "jsonl" {
		return json.NewEncoder(out).Encode(failure)
	}
	if failure.Outcome == "not_sent" {
		_, err := fmt.Fprintln(out, failure.Message, "No request was sent.", failure.NextStep)
		return err
	}
	_, err := fmt.Fprintln(out, failure.Message, failure.NextStep)
	return err
}

// SanitizeAdminKeyCreateError converts untyped errors for this operation to a fixed diagnostic.
func SanitizeAdminKeyCreateError(cmd *cli.Command, failure error) error {
	var safe *adminKeyCreateError
	if errors.As(failure, &safe) {
		return failure
	}
	for _, creation := range keyCreations {
		if creation.resource == commands.ResourceName(cmd) {
			return creation.failure("invalid_arguments", "not_sent", "Invalid "+creation.requestLabel()+" creation options.", "Check "+creation.help+".", 3)
		}
	}
	return failure
}
