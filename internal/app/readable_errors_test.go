package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openai/openai-cli/internal/commands/webhooks"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/packages/ssestream"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestReadableErrorCancellationTimeoutAndConnection(t *testing.T) {
	const privateURL = "https://synthetic.example.invalid/?token=synthetic-secret"
	for _, test := range []struct {
		name string
		err  error
		want string
	}{
		{"canceled context", context.Canceled, "Request canceled.\n"},
		{"canceled request", &url.Error{Op: "Post", URL: privateURL, Err: context.Canceled}, "Request canceled.\n"},
		{"wrapped cancellation", fmt.Errorf("synthetic-private-prompt: %w", &url.Error{Op: "Post", URL: privateURL, Err: context.Canceled}), "Request canceled.\n"},
		{"joined cancellation", errors.Join(errors.New("synthetic-secret"), context.Canceled), "Request canceled.\n"},
		{"deadline", &url.Error{Op: "Post", URL: privateURL, Err: context.DeadlineExceeded}, "The request timed out."},
		{"network timeout", &url.Error{Op: "Post", URL: privateURL, Err: &net.DNSError{Name: "synthetic-private-prompt", IsTimeout: true}}, "The request timed out."},
		{"connection", &url.Error{Op: "Post", URL: privateURL, Err: errors.New("synthetic-private-prompt \x1b]52;c;synthetic-secret\a")}, "Could not connect to the API."},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := readableErrorTestCommand(t)
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(root, test.err, &out))
			require.Contains(t, out.String(), test.want)
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			if strings.Contains(test.name, "cancel") {
				require.Equal(t, test.want, out.String())
			} else if test.name != "connection" {
				require.Contains(t, out.String(), "check its status before repeating it")
			}
		})
	}
}

func TestReadableAPIErrorSummaryDoesNotEchoResponseDetails(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		code   string
		want   string
	}{
		{"authentication", http.StatusUnauthorized, "invalid_api_key", "./openai help setup"},
		{"permissions", http.StatusForbidden, "synthetic-private-code", "The API denied access to this resource.\nCheck your key's permissions and its project access."},
		{"not found", http.StatusNotFound, "synthetic-private-code", "The requested resource is unavailable.\nCheck the resource or model ID and your key's access to it."},
		{"invalid argument", http.StatusBadRequest, "synthetic-private-code", "The API rejected the request."},
		{"unprocessable argument", http.StatusUnprocessableEntity, "synthetic-private-code", "The API rejected the request."},
		{"quota", http.StatusTooManyRequests, "insufficient_quota", "API usage or billing limit reached."},
		{"rate", http.StatusTooManyRequests, "synthetic-private-code", "Wait before trying again."},
		{"conflict", http.StatusConflict, "synthetic-private-code", "Check its current status."},
		{"request timeout", http.StatusRequestTimeout, "synthetic-private-code", "Check its status before trying again."},
		{"gateway timeout", http.StatusGatewayTimeout, "synthetic-private-code", "Check its status before trying again."},
		{"server", http.StatusInternalServerError, "synthetic-private-code", "The API is temporarily unavailable."},
		{"unknown status", 499, "synthetic-private-code", "The API could not complete the request."},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := readableErrorTestCommand(t)
			request, err := http.NewRequest(http.MethodPost, "https://synthetic.example.invalid/?token=synthetic-secret", nil)
			require.NoError(t, err)
			request.Header.Set("Authorization", "Bearer synthetic-secret")
			apierr := &openai.Error{
				StatusCode: test.status, Code: test.code, Request: request,
				Message: "synthetic-private-prompt https://synthetic.example.invalid/?token=synthetic-secret \x1b]52;c;synthetic-secret\a\u202e",
				Param:   "synthetic-private-param",
			}
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(root, fmt.Errorf("synthetic-wrapper: %w", apierr), &out))
			require.Contains(t, out.String(), test.want)
			require.Contains(t, out.String(), fmt.Sprintf("HTTP %d", test.status))
			if test.status == http.StatusUnauthorized || test.status == http.StatusForbidden {
				require.NotContains(t, out.String(), "--format-error json")
			} else {
				require.Contains(t, out.String(), "--format-error json")
			}
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			if test.status == http.StatusUnauthorized {
				require.Contains(t, out.String(), "./openai help setup")
			}
		})
	}
}

func TestReadableBillingLimit(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	const code = "billing_hard_limit_reached"
	const kind = "billing_limit_user_error"
	for _, test := range []struct {
		name        string
		status      int
		code, kind  string
		foreign     bool
		wantBilling bool
	}{
		{"images", 400, code, kind, false, true},
		{"other provider", 400, code, kind, true, true},
		{"wrong type", 400, code, "invalid_request_error", false, false},
		{"wrong code", 400, "invalid_argument", kind, false, false},
		{"wrong status", 422, code, kind, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			u := "https://api.openai.com/v1/images/generations"
			if test.foreign {
				u = "https://synthetic-private.invalid/v1/images/generations"
			}
			request, err := http.NewRequest(http.MethodPost, u, nil)
			require.NoError(t, err)
			failure := &openai.Error{
				StatusCode: test.status, Code: test.code, Type: test.kind,
				Message: "synthetic-private", Response: &http.Response{Request: request},
			}
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t), failure, &out))
			message := out.String()
			require.Equal(t, test.wantBilling, strings.Contains(message, "funding source"))
			require.Equal(t, test.wantBilling && !test.foreign, strings.Contains(message, "https://help.openai.com/en/articles/6614161-how-can-i-contact-support"))
			require.NotContains(t, message, "synthetic-private")
			if test.wantBilling {
				require.Contains(t, message, "billing administrator")
				require.NotContains(t, message, "add credits")
				require.NotContains(t, message, "inactive")
			}
		})
	}
}

func TestReadable429Guidance(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	const wait = "Wait before trying again."
	const credit = "add credits only if that balance is depleted.\nhttps://developers.openai.com/api/docs/guides/rate-limits#handle-a-429-after-sdk-retries"
	const inactive = "review payment details.\nhttps://help.openai.com/en/articles/6614161-how-can-i-contact-support"
	const key = "Check the spending limit for this API key.\nhttps://developers.openai.com/api/docs/guides/spend-limits"
	const project = "Check the affected project's billing and enforced spend limit.\nhttps://developers.openai.com/api/docs/guides/spend-limits"
	const stop = "The API asked this client to stop retrying."
	for _, test := range []struct {
		name, code, kind, directive, want string
	}{
		{"inactive", "billing_not_active", "billing_not_active", "false", inactive},
		{"inactive without a directive", "billing_not_active", "billing_not_active", "", inactive},
		{"key cap", "api_key_spend_limit_exceeded", "insufficient_quota", "false", key},
		{"key cap without a directive", "api_key_spend_limit_exceeded", "insufficient_quota", "", key},
		{"project cap", "project_spend_limit_exceeded", "insufficient_quota", "", project},
		{"organization cap", "organization_spend_limit_exceeded", "insufficient_quota", "", "https://developers.openai.com/api/docs/guides/spend-limits"},
		{"type alone", "synthetic-private-code", "billing_not_active", "", wait},
		{"stop with delay", "rate_limit_exceeded", "rate_limit_error", "false", stop},
		{"unknown stop", "synthetic-private-code", "synthetic-private-type", "false", stop},
		{"credit", "credit_balance_exhausted", "insufficient_quota", "false", credit},
		{"credit without a directive", "credit_balance_exhausted", "insufficient_quota", "", credit},
		{"temporary", "rate_limit_exceeded", "rate_limit_error", "", wait},
		{"positive directive", "rate_limit_exceeded", "rate_limit_error", "true", wait},
		{"invalid directive", "rate_limit_exceeded", "rate_limit_error", "FALSE", wait},
	} {
		t.Run(test.name, func(t *testing.T) {
			headers := http.Header{"X-Request-Id": {"req_synthetic"}, "Retry-After": {"30"}}
			if test.directive != "" {
				headers.Set("X-Should-Retry", test.directive)
			}
			request, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/embeddings", nil)
			require.NoError(t, err)
			failure := &openai.Error{
				StatusCode: http.StatusTooManyRequests, Code: test.code, Type: test.kind,
				Message: "https://synthetic-private.invalid/", Response: &http.Response{Header: headers, Request: request},
			}
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t), failure, &out))
			message := out.String()
			require.Contains(t, message, test.want)
			if test.want == credit || test.want == inactive {
				require.Contains(t, message, "organization and funding source pay for this request")
				require.Contains(t, message, "ask whoever manages billing for this project")
				require.Contains(t, message, "Select that organization")
			}
			if test.code == "organization_spend_limit_exceeded" {
				require.Contains(t, message, "Ask an organization owner to inspect that limit")
			}
			require.Equal(t, test.want == wait, strings.Contains(message, wait))
			require.Contains(t, message, "HTTP 429")
			require.Contains(t, message, "Request ID: req_synthetic")
			require.NotContains(t, message, "synthetic-private")
		})
	}
}

func TestReadableBillingLinksRequireTheOpenAIEndpoint(t *testing.T) {
	for _, tc := range []struct{ name, base, destination, host string }{
		{"custom provider", "https://synthetic-private.invalid/v1", "https://synthetic-private.invalid/v1/embeddings", ""},
		{"redirect", "", "https://synthetic-private.invalid/v1/embeddings", ""},
		{"host override", "", "https://api.openai.com/v1/embeddings", "synthetic-private.invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OPENAI_BASE_URL", tc.base)
			first, err := http.NewRequest(http.MethodPost, "https://api.openai.com/v1/embeddings", nil)
			require.NoError(t, err)
			last, err := http.NewRequest(http.MethodPost, tc.destination, nil)
			require.NoError(t, err)
			last.Host = tc.host
			failure := &openai.Error{StatusCode: 429, Code: "credit_balance_exhausted", Request: first, Response: &http.Response{Request: last}}
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t), failure, &out))
			require.Contains(t, out.String(), "funding source")
			require.NotContains(t, out.String(), "https://")
			require.NotContains(t, out.String(), "synthetic-private")
		})
	}
}

func TestReadableFetchRetryGuidance(t *testing.T) {
	const stop = "The API asked this client to stop retrying."
	const fetch = "Try fetching the data again in a moment."
	for _, test := range []struct {
		method          string
		status          int
		directive, want string
	}{
		{"GET", 500, "false", stop},
		{"GET", 503, "false", stop},
		{"HEAD", 502, "false", stop},
		{"OPTIONS", 408, "false", stop},
		{"GET", 504, "false", stop},
		{"GET", 500, "", fetch},
		{"GET", 503, "FALSE", fetch},
		{"POST", 503, "false", "The API may have received the request."},
	} {
		t.Run(fmt.Sprintf("%s %d %s", test.method, test.status, test.directive), func(t *testing.T) {
			apierr := &openai.Error{StatusCode: test.status, Request: &http.Request{Method: test.method}}
			if test.directive != "" {
				apierr.Response = &http.Response{Header: http.Header{"X-Should-Retry": {test.directive}}}
			}
			message := readableAPIErrorMessage(readableErrorTestCommand(t), apierr, apierr)
			require.Contains(t, message, test.want)
			require.Equal(t, test.want == fetch, strings.Contains(message, fetch))
		})
	}
}

func TestReadableVideosListNotFoundEndpoint(t *testing.T) {
	const official = "https://api.openai.com/v1/videos"
	for _, tc := range []struct {
		name, target, redirect string
		retired                bool
	}{
		{"default", official, "", true},
		{"page", "https://API.OPENAI.COM:443/v1/videos?after=video_fixture", "", true},
		{"custom host", "https://example.com/v1/videos", "", false},
		{"custom port", "https://api.openai.com:8443/v1/videos", "", false},
		{"other version", "https://api.openai.com/v2/videos", "", false},
		{"redirected", official, "https://api.openai.com/proxy/failure", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tc.target, nil)
			require.NoError(t, err)
			apierr := &openai.Error{StatusCode: http.StatusNotFound, Request: req}
			if tc.redirect != "" {
				final, err := http.NewRequest(http.MethodGet, tc.redirect, nil)
				require.NoError(t, err)
				apierr.Response = &http.Response{Request: final}
			}
			got := readableVideosListNotFound(apierr)
			if tc.retired {
				require.Contains(t, got, legacyVideosRetirementNotice)
			} else {
				require.Equal(t, "Could not list videos at the configured endpoint.", got)
			}
		})
	}
}

func TestReadableAPIErrorDetailsHandleUnknownOrMissingStatus(t *testing.T) {
	for _, tc := range []struct {
		status int
		text   string
	}{
		{http.StatusInternalServerError, "\n\nHTTP 500: Internal Server Error.\n"},
		{599, "\n\nHTTP 599.\n"},
		{0, "The API could not complete the request.\n"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t), &openai.Error{StatusCode: tc.status}, &out))
			require.Contains(t, out.String(), tc.text)
			require.NotContains(t, out.String(), "HTTP 0")
			require.NotContains(t, out.String(), ": .")
		})
	}
	var out bytes.Buffer
	err := requestIDError(t, 0, "req_synthetic")
	require.NoError(t, ShowCommandError(readableErrorTestCommand(t), err, &out))
	require.Contains(t, out.String(), "Contact the API provider with the request ID below.\n\nRequest ID: req_synthetic")
	require.NotContains(t, out.String(), "HTTP 0")
}

func TestReadableErrorFormatRouting(t *testing.T) {
	for _, test := range []struct {
		name    string
		args    []string
		format  string
		summary bool
	}{
		{"default", nil, "text", true},
		{"explicit auto", []string{"--format", "auto"}, "text", true},
		{"explicit text", []string{"--format", "text"}, "text", true},
		{"success extraction", []string{"--transform", "data.0"}, "text", true},
		{"success raw output", []string{"--raw-output"}, "text", true},
		{"pretty success", []string{"--format", "pretty"}, "text", true},
		{"explore success", []string{"--format", "explore"}, "text", true},
		{"JSON errors with JSON output", []string{"--format", "json"}, "json", false},
		{"JSONL errors with JSONL output", []string{"--format", "jsonl"}, "jsonl", false},
		{"raw errors with raw output", []string{"--format", "raw"}, "raw", false},
		{"YAML errors with YAML output", []string{"--format", "yaml"}, "yaml", false},
		{"case normalization", []string{"--format", "JSON"}, "json", false},
		{"text error override", []string{"--format", "json", "--format-error", "text"}, "text", true},
		{"auto error override", []string{"--format", "json", "--format-error", "auto"}, "text", true},
		{"JSON error override", []string{"--format", "text", "--format-error", "json"}, "json", false},
		{"JSON error case override", []string{"--format", "yaml", "--format-error", "JSON"}, "json", false},
		{"error extraction", []string{"--transform-error", "message"}, "json", false},
		{"auto error extraction", []string{"--format", "yaml", "--format-error", "auto", "--transform-error", "message"}, "json", false},
		{"text error extraction", []string{"--format-error", "text", "--transform-error", "message"}, "text", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := readableErrorTestCommand(t, test.args...)
			require.Equal(t, test.format, errorOutputFormat(root))
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(root, &openai.Error{StatusCode: http.StatusBadRequest}, &out))
			if test.summary {
				require.Contains(t, out.String(), "The API rejected the request.")
			} else {
				require.NotContains(t, out.String(), "The API rejected the request.")
			}
		})
	}
}

type errorSink struct{ err error }

func (w errorSink) Write([]byte) (int, error) { return 0, w.err }

type shortErrorSink struct{}

func (shortErrorSink) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestCommandErrorPreservesWriterFailures(t *testing.T) {
	cause := errors.New("synthetic writer failure")
	apierr := &openai.Error{StatusCode: http.StatusBadRequest}
	require.NoError(t, json.Unmarshal([]byte(`{"message":"synthetic response","code":"invalid_value"}`), apierr))
	streamerr := &ssestream.StreamError{Event: ssestream.Event{Data: []byte(`{"error":{"message":"synthetic stream failure"}}`)}}
	for _, format := range []string{"auto", "text", "json", "jsonl", "raw", "yaml", "pretty", "explore"} {
		for _, failure := range []error{apierr, streamerr, errors.New("synthetic local failure")} {
			t.Run(format+fmt.Sprintf("/%T", failure), func(t *testing.T) {
				root := readableErrorTestCommand(t, "--format-error", format)
				require.ErrorIs(t, ShowCommandError(root, failure, errorSink{cause}), cause)
				require.ErrorIs(t, ShowCommandError(root, failure, shortErrorSink{}), io.ErrShortWrite)
			})
		}
	}
}

func TestCommandErrorStructuredLocalFallbackDoesNotEchoDiagnostic(t *testing.T) {
	for _, format := range []string{"auto", "text", "json", "jsonl", "raw", "yaml", "pretty", "explore"} {
		t.Run(format, func(t *testing.T) {
			root := readableErrorTestCommand(t, "--format-error", format)
			var out bytes.Buffer
			err := errors.New("synthetic-private-prompt https://synthetic.invalid/?token=synthetic-secret \x1b]52;c;synthetic-secret\a\u202e")
			require.NoError(t, ShowCommandError(root, err, &out))
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			if format == "auto" || format == "text" {
				require.Contains(t, out.String(), "The CLI could not identify why this command failed.")
				require.Contains(t, out.String(), "./openai --help")
			} else {
				require.Contains(t, out.String(), "The command could not be completed.")
			}
		})
	}
}

func TestCommandErrorOutputFailureHumanGuidance(t *testing.T) {
	const humanMessage = "Could not write command output. Check your terminal, output file, or receiving command."
	const machineMessage = "The command could not be completed. Check your arguments with --help."
	cause := errors.New("synthetic-private-prompt https://synthetic.invalid/?token=synthetic-secret \x1b]52;c;synthetic-secret\a")
	writer := clioutput.Writer{Context: t.Context(), Sink: errorSink{cause}}
	_, failure := writer.Write([]byte("synthetic output"))
	var writeFailure *clioutput.WriteError
	require.ErrorAs(t, failure, &writeFailure)
	for _, test := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"human", nil, humanMessage},
		{"quiet", []string{"--quiet"}, humanMessage},
		{"JSON", []string{"--format-error", "json"}, machineMessage},
		{"extraction", []string{"--format-error", "text", "--transform-error", "message"}, machineMessage},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t, test.flags...), failure, &out))
			if test.name == "JSON" {
				var value map[string]string
				require.NoError(t, json.Unmarshal(out.Bytes(), &value))
				require.Equal(t, map[string]string{"message": test.want}, value)
			} else {
				require.Equal(t, test.want+"\n", out.String())
			}
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			require.ErrorIs(t, failure, cause)
		})
	}
	var value any
	syntaxFailure := json.Unmarshal([]byte(`{"synthetic-private-prompt":`), &value)
	require.Error(t, syntaxFailure)
	for _, test := range []struct {
		name  string
		cause error
	}{
		{"cancellation", context.Canceled},
		{"deadline", context.DeadlineExceeded},
		{"syntax", syntaxFailure},
		{"file", &os.PathError{Op: "write", Path: "synthetic-private-output", Err: os.ErrPermission}},
		{"API", &openai.Error{StatusCode: http.StatusForbidden}},
	} {
		t.Run("precedence/"+test.name, func(t *testing.T) {
			root := readableErrorTestCommand(t)
			var baseline, out bytes.Buffer
			require.NoError(t, ShowCommandError(root, test.cause, &baseline))
			joined := errors.Join(failure, test.cause)
			require.NoError(t, ShowCommandError(root, joined, &out))
			require.Equal(t, baseline.String(), out.String())
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			require.ErrorIs(t, joined, cause)
			require.ErrorIs(t, joined, test.cause)
		})
	}
}

func TestCommandErrorInvalidFormatStillPresentsSafely(t *testing.T) {
	root := readableErrorTestCommand(t, "--format-error", "synthetic-secret")
	var out bytes.Buffer
	require.NoError(t, ShowCommandError(root, errors.New("synthetic-secret"), &out))
	assertReadableErrorContainsNoPrivateDetails(t, out.String())
	require.NotEmpty(t, out.String())
}

func readableErrorTestCommand(t *testing.T, args ...string) *cli.Command {
	t.Helper()
	root := &cli.Command{
		Name: "openai", Writer: io.Discard, ErrWriter: io.Discard, HideHelpCommand: true,
		Metadata: map[string]any{"help-invocation": "./openai"},
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "format", Value: "auto"},
			&cli.StringFlag{Name: "format-error", Value: "auto"},
			&cli.StringFlag{Name: "transform-error"},
			&cli.StringFlag{Name: "transform"},
			&cli.BoolFlag{Name: "raw-output"},
			&cli.BoolFlag{Name: "quiet"},
		},
		Action: func(context.Context, *cli.Command) error { return nil },
	}
	require.NoError(t, root.Run(t.Context(), append([]string{"openai"}, args...)))
	return root
}

func TestReadableModelGuidanceRequiresDeclaredFlag(t *testing.T) {
	apierr := &openai.Error{StatusCode: http.StatusBadRequest, Code: "model_not_found", Param: "model"}
	for _, hasModel := range []bool{false, true} {
		command := &cli.Command{Name: "retrieve"}
		if hasModel {
			command.Flags = []cli.Flag{&requestflag.Flag[string]{Name: "model", PathParam: "model"}}
		}
		message := readableAPIArgumentMessage(apierr, command)
		require.Equal(t, hasModel, strings.Contains(message, "--model"))
	}
}

func assertReadableErrorContainsNoPrivateDetails(t *testing.T, text string) {
	t.Helper()
	// Fixed public recovery links are permitted. Arbitrary response/request
	// URLs and credential-bearing query parameters remain forbidden.
	for _, public := range []string{
		"https://github.com/openai/openai-cli/issues",
		"https://platform.openai.com/settings/organization/api-keys",
		"https://developers.openai.com/api/docs/guides/ip-allowlist",
	} {
		text = strings.ReplaceAll(text, public, "")
	}
	for _, private := range []string{"synthetic-", "https://", "token=", "\x1b", "\a", "\u202e"} {
		require.NotContains(t, text, private)
	}
}

func TestReadableStreamErrorSummaryAndCancellation(t *testing.T) {
	streamerr := &ssestream.StreamError{
		Message: "synthetic-private-prompt",
		Event:   ssestream.Event{Data: []byte(`{"error":{"message":"synthetic-private-prompt","code":"synthetic-private-code"}}`)},
	}
	for _, test := range []struct {
		name    string
		failure error
		flags   []string
		want    string
	}{
		{"wrapped stream", fmt.Errorf("synthetic-private-wrapper: %w", streamerr), nil, "The response stream failed.\nOutput may be incomplete."},
		{"canceled stream", errors.Join(streamerr, context.Canceled), nil, "Request canceled.\n"},
		{"canceled structured stream", errors.Join(streamerr, context.Canceled), []string{"--format-error", "json"}, "Request canceled."},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t, test.flags...), test.failure, &out))
			require.Contains(t, out.String(), test.want)
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
			require.NotContains(t, out.String(), "status_code")
			if test.name == "wrapped stream" {
				require.Contains(t, out.String(), "--format-error json")
			}
		})
	}
}

func TestStructuredStreamErrorWithoutJSONData(t *testing.T) {
	for _, data := range []string{"", "null", "synthetic-private-data", `{"error":`} {
		t.Run(data, func(t *testing.T) {
			var out bytes.Buffer
			failure := &ssestream.StreamError{Message: "synthetic-private-prompt", Event: ssestream.Event{Data: []byte(data)}}
			require.NoError(t, ShowCommandError(readableErrorTestCommand(t, "--format-error", "json"), failure, &out))
			var payload map[string]any
			require.NoError(t, json.Unmarshal(out.Bytes(), &payload))
			require.Equal(t, "The response stream failed. Output may be incomplete.\nFor API error details, add --format-error json.", payload["message"])
			require.NotContains(t, payload, "status_code")
			assertReadableErrorContainsNoPrivateDetails(t, out.String())
		})
	}
}

func TestWebhookDiscoveryErrorPreservesAPIFormatsAndKnownOutcome(t *testing.T) {
	apierr := &openai.Error{StatusCode: http.StatusUnauthorized}
	require.NoError(t, json.Unmarshal([]byte(`{"message":"synthetic-private-response","code":"invalid_api_key","future_field":true}`), apierr))
	failure := &webhooks.WorkflowError{Message: "Could not load webhook event types.\nNo endpoint was created.", Cause: apierr}
	for _, format := range []string{"auto", "text", "json", "jsonl", "raw", "yaml", "pretty", "explore"} {
		t.Run(format, func(t *testing.T) {
			root := readableErrorTestCommand(t, "--format-error", format)
			var before, after bytes.Buffer
			require.NoError(t, ShowCommandError(root, apierr, &before))
			require.NoError(t, ShowCommandError(root, failure, &after))
			if format == "auto" || format == "text" {
				require.Contains(t, after.String(), "Could not load webhook event types.\nNo endpoint was created.")
				require.NotContains(t, after.String(), "synthetic-private-response")
				require.NotContains(t, before.String(), "No endpoint was created")
			} else {
				require.Equal(t, before.String(), after.String())
			}
		})
	}
	root := readableErrorTestCommand(t, "--transform-error", "future_field")
	var out bytes.Buffer
	require.NoError(t, ShowCommandError(root, failure, &out))
	require.Equal(t, "true\n", out.String())
	require.ErrorIs(t, failure, apierr)
}

func TestWebhookCreateAPIFailurePreservesFormatsAndIdentity(t *testing.T) {
	apierr := &openai.Error{StatusCode: http.StatusInternalServerError}
	require.NoError(t, json.Unmarshal([]byte(`{"message":"synthetic-private-response","code":"server_error","future_field":true}`), apierr))
	// Presenter fixture has no invocation context. Feature and public-command tests cover wrapping.
	failure := &webhooks.WorkflowError{Message: "Webhook creation is unconfirmed. The endpoint may already exist.\nBefore repeating create, check the endpoint list for the requested name and URL.\nUse webhooks list with your original authentication, project, organization, and API settings.", Cause: apierr}
	var underlying *openai.Error
	require.ErrorIs(t, failure, apierr)
	require.ErrorAs(t, failure, &underlying)
	require.Same(t, apierr, underlying)
	for _, format := range []string{"auto", "text", "json", "jsonl", "raw", "yaml", "pretty", "explore"} {
		t.Run(format, func(t *testing.T) {
			root := readableErrorTestCommand(t, "--format-error", format)
			var before, after bytes.Buffer
			require.NoError(t, ShowCommandError(root, apierr, &before))
			require.NoError(t, ShowCommandError(root, failure, &after))
			if format == "auto" || format == "text" {
				require.Contains(t, after.String(), "Webhook creation is unconfirmed.")
				require.Contains(t, after.String(), "webhooks list with your original authentication, project, organization, and API settings")
				require.NotContains(t, after.String(), "synthetic-private-response")
			} else {
				require.Equal(t, before.String(), after.String())
			}
		})
	}
	root := readableErrorTestCommand(t, "--transform-error", "future_field")
	var out bytes.Buffer
	require.NoError(t, ShowCommandError(root, failure, &out))
	require.Equal(t, "true\n", out.String())
}

func TestWebhookCreateTransportFailurePreservesFallbackAndIdentity(t *testing.T) {
	failure := &url.Error{Op: "Post", URL: "https://example.invalid/?token=synthetic-private", Err: io.EOF}
	for _, flags := range [][]string{nil, {"--format-error", "text"},
		{"--format", "json", "--format-error", "text"}, {"--format", "json"},
		{"--format-error", "json"}, {"--format-error", "jsonl"}, {"--format-error", "raw"},
		{"--format-error", "yaml"}, {"--transform-error", "message"},
		{"--format-error", "text", "--transform-error", "message"},
	} {
		root := readableErrorTestCommand(t, flags...)
		got := wrapWebhookAppCreateError(t.Context(), root, failure)
		require.ErrorIs(t, got, failure)
		var transport *url.Error
		require.ErrorAs(t, got, &transport)
		require.Same(t, failure, transport)
		var before, after bytes.Buffer
		require.NoError(t, ShowCommandError(root, failure, &before))
		require.NoError(t, ShowCommandError(root, got, &after))
		if errorOutputFormat(root) == "text" && root.String("transform-error") == "" {
			require.Contains(t, after.String(), before.String())
			require.Contains(t, after.String(), "Webhook creation is unconfirmed.")
			require.Contains(t, after.String(), "webhooks list")
			require.NotContains(t, after.String(), "synthetic-private")
		} else {
			require.Same(t, failure, got)
			require.Equal(t, before.String(), after.String())
		}
	}
	timeout := &url.Error{Op: "Post", URL: "https://example.invalid/?token=synthetic-private", Err: context.DeadlineExceeded}
	for _, flags := range [][]string{nil, {"--format-error", "json"}, {"--transform-error", "message"}} {
		root := readableErrorTestCommand(t, flags...)
		got := wrapWebhookAppCreateError(t.Context(), root, timeout)
		require.ErrorIs(t, got, context.DeadlineExceeded)
		var before, after bytes.Buffer
		require.NoError(t, ShowCommandError(root, timeout, &before))
		require.NoError(t, ShowCommandError(root, got, &after))
		if len(flags) == 0 {
			require.Contains(t, after.String(), before.String())
			require.Contains(t, after.String(), "The request timed out.")
			require.Contains(t, after.String(), "webhooks list")
			require.NotContains(t, after.String(), "synthetic-private")
		} else {
			require.Same(t, timeout, got)
			require.Equal(t, before.String(), after.String())
		}
	}
	root := readableErrorTestCommand(t)
	for _, unchanged := range []error{
		&url.Error{Op: "Get", Err: io.EOF},
		&url.Error{Op: "Post", Err: context.Canceled},
		&url.Error{Op: "Post", Err: errors.New("mTLS does not support HTTPS proxies")},
		errors.New("mTLS client certificate and key files must be configured together"),
	} {
		require.Same(t, unchanged, wrapWebhookAppCreateError(t.Context(), root, unchanged))
	}
}

func TestWebhookRecoveryErrorsPreserveCausesAndPrivacy(t *testing.T) {
	private := "private-home-secret-token"
	for _, cause := range []error{
		&os.PathError{Op: "write", Path: "/" + private, Err: os.ErrPermission},
		&os.LinkError{Op: "link", Old: "/" + private, New: "/other-private-path", Err: os.ErrPermission},
		errors.Join(&os.PathError{Op: "write", Path: "/" + private, Err: os.ErrPermission}, errors.New(private)),
		context.DeadlineExceeded,
	} {
		failure := &webhooks.WorkflowError{Message: "Webhook creation did not finish cleanly. The endpoint may already exist. Use webhooks list with your original authentication, project, organization, and API settings before repeating create.", Cause: cause}
		for _, wrapped := range []error{failure, fmt.Errorf("%s: %w", private, failure), errors.Join(errors.New(private), failure)} {
			message := localErrorMessage(&cli.Command{}, wrapped)
			if !errors.Is(wrapped, cause) || strings.Contains(message, private) ||
				!strings.Contains(message, "original authentication, project, organization, and API settings") ||
				!strings.Contains(message, "before repeating create") {
				t.Fatalf("unsafe or incomplete recovery: %q", message)
			}
			var output bytes.Buffer
			if err := ShowCommandError(readableErrorTestCommand(t), wrapped, &output); err != nil ||
				strings.Contains(output.String(), private) || !strings.Contains(output.String(), message) {
				t.Fatalf("presenter lost safe recovery: error=%v output=%q", err, output.String())
			}
		}
	}
	canceled := errors.Join(context.Canceled, &webhooks.WorkflowError{Message: "Creation may exist.", Cause: os.ErrPermission})
	if got := localErrorMessage(&cli.Command{}, canceled); got != "Request canceled." {
		t.Fatalf("cancellation lost precedence: %q", got)
	}
}

func TestWebhookSubmittedCancellationUsesExistingErrorPresenter(t *testing.T) {
	const private = "synthetic-private-path-token"
	cause := errors.Join(context.Canceled, &os.PathError{Op: "write", Path: private, Err: os.ErrPermission})
	failure := &webhooks.CreateCanceledError{Cause: cause}
	for _, format := range []string{"text", "json", "jsonl"} {
		for _, wrapped := range []error{failure, fmt.Errorf("%s: %w", private, failure), errors.Join(errors.New(private), failure)} {
			var out bytes.Buffer
			if err := ShowCommandError(readableErrorTestCommand(t, "--format-error", format), wrapped, &out); err != nil {
				t.Fatal(err)
			}
			message := strings.TrimSpace(out.String())
			if format != "text" {
				var value struct{ Message string }
				if err := json.Unmarshal(out.Bytes(), &value); err != nil {
					t.Fatalf("structured cancellation was polluted: %v, %q", err, out.String())
				}
				message = value.Message
			}
			if message != failure.Error() || strings.Contains(out.String(), private) || !errors.Is(wrapped, context.Canceled) {
				t.Fatalf("submitted cancellation lost safe recovery: %q", out.String())
			}
		}
	}
}

// Exercise the public feature decorator while retaining app-owned presenter assertions.
func wrapWebhookAppCreateError(ctx context.Context, root *cli.Command, failure error) error {
	if root == nil {
		root = &cli.Command{Name: "openai", Writer: io.Discard, ErrWriter: io.Discard}
	}
	create := &cli.Command{Name: "create", Action: func(context.Context, *cli.Command) error { return failure }}
	container := &cli.Command{Name: "openai", Commands: []*cli.Command{{Name: "webhooks", Commands: []*cli.Command{create}}}}
	webhooks.Configure(container, webhookCommandOptions())
	return create.Action(ctx, root)
}
