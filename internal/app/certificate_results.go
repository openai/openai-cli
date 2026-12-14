package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/jsonview"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type certificateRequestKey struct{}

type certificateRequest struct {
	status int
	target string
}

func certificateRequestFrom(ctx context.Context) *certificateRequest {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(certificateRequestKey{}).(*certificateRequest)
	return state
}

// The generated action resolves positional parameters and piped input later.
// Share its invocation context with request preparation and readable output.
func configureCertificateResults(root *cli.Command) {
	for _, route := range [][2]string{
		{"admin:organization:certificates", "create"},
		{"admin:organization:certificates", "activate"},
		{"admin:organization:projects:certificates", "activate"},
	} {
		group := root.Command(route[0])
		if group == nil {
			continue
		}
		command := group.Command(route[1])
		if command == nil {
			continue
		}
		previous := command.Before
		command.Before = func(ctx context.Context, cmd *cli.Command) (context.Context, error) {
			if previous != nil {
				var err error
				ctx, err = previous(ctx, cmd)
				if err != nil {
					return ctx, err
				}
			}
			root := cmd.Root()
			if root.Bool("quiet") || root.Bool("raw-output") || root.String("transform") != "" ||
				resolvedOutputFormat(ShowJSONOpts{Format: root.String("format")}) != "text" {
				return ctx, nil
			}
			return context.WithValue(ctx, certificateRequestKey{}, &certificateRequest{}), nil
		}
	}
}

// Limit only the input inspected for optional receipt labels. Always send the
// full request and preserve all returned records, even for large ID lists.
const maxActivationLabelInput = 512

func (state *certificateRequest) options(cmd *cli.Command, body []byte) []option.RequestOption {
	if cmd.Name == "activate" {
		state.target = "the organization"
		if commands.ResourceName(cmd) == "admin:organization:projects:certificates" {
			state.target = "the selected project"
			if project := cmd.String("project-id"); len(project) <= maxActivationLabelInput && certificateProjectID.MatchString(project) {
				state.target = "project " + project
			}
		}
		state.target += requestedCertificates(body)
	}
	return []option.RequestOption{option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		response, err := next(req)
		// A redirect can return a different certificate or turn a POST into a GET.
		state.status = 0
		if err == nil && response != nil && response.Request != nil && response.Request.Response == nil &&
			response.Request.Method == http.MethodPost && response.Request.URL != nil && response.Request.URL.String() == req.URL.String() {
			state.status = response.StatusCode
		}
		return response, err
	})}
}

// Never echo arbitrary text from piped input or expanded files. Use the final
// JSON body so a receipt describes the request even when flags were overridden.
var (
	certificateProjectID = regexp.MustCompile(`^proj[_-][a-zA-Z0-9_-]+$`)
	certificateID        = regexp.MustCompile(`^cert[_-][a-zA-Z0-9_-]+$`)
)

func requestedCertificates(body []byte) string {
	if len(body) > maxActivationLabelInput {
		return ""
	}
	values := gjson.GetBytes(body, "certificate_ids")
	if !values.IsArray() {
		return ""
	}
	var ids []string
	values.ForEach(func(_, id gjson.Result) bool {
		if !certificateID.MatchString(id.Str) {
			ids = nil
			return false
		}
		ids = append(ids, id.Str)
		return true
	})
	if len(ids) == 0 {
		return ""
	}
	return " (" + strings.Join(ids, ", ") + ")"
}

func showCertificateUpload(value gjson.Result, opts ShowJSONOpts) (bool, error) {
	state := certificateRequestFrom(opts.Context)
	if state == nil || state.target != "" || opts.OutputKind != OutputResponse {
		return false, nil
	}
	out := clioutput.Writer{Context: opts.Context, Sink: opts.Stdout}
	if state.status >= 200 && state.status < 300 && value.Type == gjson.Null {
		return true, readable.WriteText(out, "The API did not confirm the upload. Check the organization certificate list before retrying.")
	}
	if state.status != http.StatusOK {
		return false, nil
	}
	details, err := transform.CertificateUpload(opts.Context, value, transform.Route{Operation: opts.Operation, OutputKind: opts.OutputKind})
	if err != nil || !details.Exists() {
		return err != nil, err
	}
	active := "not reported"
	switch value.Get("active").Type {
	case gjson.True:
		active = "yes"
	case gjson.False:
		active = "no"
	}
	message := "Certificate uploaded: " + readable.InlineText(value.Get("id").Str) + "\nActive for the organization: " + active
	if err := readable.WriteText(out, message); err != nil {
		return true, err
	}
	if details.Raw != "{}" {
		if err := readable.Write(out, details); err != nil {
			return true, err
		}
	}
	switch value.Get("active").Type {
	case gjson.False:
		err = readable.WriteText(out, "To use this certificate, activate it for the intended project.")
	case gjson.Null:
		err = readable.WriteText(out, "Uploading a certificate does not activate it.")
	}
	if err == nil {
		recordDefaultAPIResponse(opts)
	}
	return true, errors.Join(err, opts.Context.Err())
}

func (state *certificateRequest) activationMessage() string {
	message := "Activation request for " + state.target + "."
	if state.status == http.StatusAccepted {
		message = "The API accepted the activation request for " + state.target + "."
	}
	return message + "\nThis command did not test mTLS enforcement."
}

func (state *certificateRequest) writeActivation(iter jsonview.Iterator[clioutput.JSON], output clioutput.ReadableOptions) error {
	output.EmptyText = "The CLI could not confirm activation. Check the active certificates before retrying."
	if err := clioutput.WriteReadableIterator(iter, output); err != nil {
		if output.DiagnosticsAllowed && output.Context.Err() == nil && errors.Is(err, io.EOF) {
			return &commands.LocalError{Message: state.activationMessage() + "\nThe API returned an empty response. Check the active certificates before retrying.", Cause: err}
		}
		return err
	}
	return readable.WriteText(clioutput.Writer{Context: output.Context, Sink: output.Stdout}, state.activationMessage())
}
