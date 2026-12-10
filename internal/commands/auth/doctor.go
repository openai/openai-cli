package auth

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// DoctorFormatGuidance also applies when the global parser rejects --format before dispatch.
const DoctorFormatGuidance = "Doctor supports --format auto, text, or json."

// RegisterDoctor installs a local, bounded readiness diagnostic.
func RegisterDoctor(root *cli.Command, defaults func(*cli.Command) []option.RequestOption) {
	if root.Command("doctor") != nil {
		return
	}
	root.Commands = append(root.Commands, &cli.Command{
		Name: "doctor", Usage: "Check configuration sources and optionally test API access",
		UsageText: "openai doctor [FLAGS]",
		Description: "Doctor runs offline by default. It shows configuration sources without changing settings.\n\n" +
			"Remote endpoints require HTTPS. Doctor warns about HTTP on localhost or a loopback IP address. " +
			"A missing API credential also triggers a warning. Warnings alone return exit status 0.\n\n" +
			"Configuration errors produce no report. Failed TCP and incomplete online checks still print a report. " +
			"These failures return exit status 1. Check that you trust the configured endpoint before using --online.\n\n" +
			"Choose --format auto, text, or json. With --format json, errors use JSON on stderr unless you set --format-error.",
		HideHelpCommand: true,
		Action: func(ctx context.Context, cmd *cli.Command) error {
			dialer := net.Dialer{Timeout: 3 * time.Second}
			return runDoctor(ctx, cmd, dialer.DialContext, defaults)
		},
		Flags: []cli.Flag{&cli.BoolFlag{
			Name: "network",
			Usage: "Try a direct TCP connection to the API host and port with a three-second timeout. " +
				"Doctor may use DNS. It bypasses proxies and sends no HTTP request or credentials. " +
				"It does not check TLS, authentication, or service health.",
		}, &cli.BoolFlag{
			Name: "online",
			Usage: "Send one GET /models to the configured base URL with your API credential and a five-second timeout. " +
				"Doctor skips redirects and retries. This read does not test inference, quota, other permissions, or service health. " +
				"Use --online or --network separately.",
		}, &cli.BoolFlag{
			Name: "status",
			Usage: "Read the public OpenAI status summary without an API credential (five-second timeout). " +
				"Aggregate events do not verify your account or workload.",
		}},
		Metadata: map[string]any{commands.LocalUtilityMetadata: true, "help-command-section": "Local tools"},
	})
}

type doctorCheck struct {
	Name          string               `json:"name"`
	Status        string               `json:"status"`
	Detail        string               `json:"detail"`
	Operation     string               `json:"operation,omitempty"`
	Reason        doctorReason         `json:"reason,omitempty"`
	HTTPStatus    int                  `json:"http_status,omitempty"`
	StatusSummary *doctorStatusSummary `json:"status_summary,omitempty"`
}

type doctorReport struct {
	Offline bool          `json:"offline"`
	Checks  []doctorCheck `json:"checks"`
	Sources doctorSources `json:"sources"`

	// Keep the copyable command separate from prose for terminal wrapping.
	setupCommand string
}

func doctorInvocation(ctx context.Context, root *cli.Command, secrets []string) string {
	// Shell quoting can split a credential that contains a quote.
	for _, key := range []string{"help-recovery-path", "help-executable-path"} {
		if path, _ := root.Metadata[key].(string); request.ContainsCredential(path, secrets) {
			return ""
		}
	}
	invocation := clihelp.RecoveryInvocation(root, cliterminal.ParentShell(ctx))
	if request.ContainsCredential(invocation, secrets) {
		return ""
	}
	return invocation
}

// DoctorHelpCommand supplies safe recovery before profile and endpoint validation.
// An empty command requires manual guidance without an executable path.
func DoctorHelpCommand(ctx context.Context, root *cli.Command) string {
	invocation := doctorInvocation(ctx, root, request.ConfiguredCredentials(root, os.LookupEnv))
	if invocation == "" {
		return ""
	}
	return invocation + " doctor --help"
}

func runDoctor(ctx context.Context, command *cli.Command, dial func(context.Context, string, string) (net.Conn, error), defaults func(*cli.Command) []option.RequestOption) error {
	return runDoctorWithStatus(ctx, command, dial, defaults, checkPublicStatus)
}

func runDoctorWithStatus(ctx context.Context, command *cli.Command, dial func(context.Context, string, string) (net.Conn, error), defaults func(*cli.Command) []option.RequestOption, statusCheck func(context.Context) (doctorCheck, error)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root := command.Root()
	if command.Args().Present() {
		help := DoctorHelpCommand(ctx, root)
		if help == "" {
			help = "the same executable with doctor --help"
		}
		return &commands.LocalError{Message: "Doctor takes no positional arguments. Use " + help + "."}
	}
	if root.IsSet("transform") || root.IsSet("raw-output") {
		return &commands.LocalError{Message: "Doctor does not support --transform or --raw-output. Use --format text or json."}
	}
	format := strings.ToLower(root.String("format"))
	if format != "auto" && format != "text" && format != "json" {
		return &commands.LocalError{Message: DoctorFormatGuidance}
	}
	network, online, status := command.Bool("network"), command.Bool("online"), command.Bool("status")
	if network && online {
		return &commands.LocalError{Message: "Choose --network for direct TCP or --online for GET /models."}
	}
	config, err := resolveAuthConfiguration(ctx, root, os.LookupEnv)
	if err != nil {
		return err
	}
	if err := request.ValidateProjectContext(config.selection, config.secrets); err != nil {
		return err
	}
	endpoint := config.endpoint
	if endpoint.Hostname() == "" {
		return &commands.LocalError{Message: "OPENAI_BASE_URL is empty. Unset it or specify a valid --base-url."}
	}
	report := doctorReport{Offline: !network && !online && !status, Sources: config.doctorSources(root), Checks: []doctorCheck{
		{Name: "configuration", Status: "ok", Detail: "Local profile and base URL configuration resolved."},
	}}
	if config.api.Configured {
		report.Checks = append(report.Checks, doctorCheck{Name: "api_credential", Status: "ok", Detail: "An API credential is configured locally. Its validity is unknown."})
	} else {
		report.addMissingCredential(doctorInvocation(ctx, root, config.secrets))
	}
	if endpoint.Scheme == "http" {
		report.Checks = append(report.Checks, doctorCheck{Name: "transport", Status: "warning", Detail: "The local endpoint uses unencrypted HTTP."})
	} else {
		report.Checks = append(report.Checks, doctorCheck{Name: "transport", Status: "ok", Detail: "The configured base URL uses HTTPS."})
	}
	var networkErr error
	if (network || online) && doctorHostContainsCredential(endpoint.Hostname(), config.secrets) {
		return &commands.LocalError{Message: "The base URL hostname contains a credential. Remove it before using --network or --online."}
	}
	if network {
		port := endpoint.Port()
		if port == "" {
			if endpoint.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		conn, dialErr := dial(ctx, "tcp", net.JoinHostPort(endpoint.Hostname(), port))
		if conn != nil {
			conn.Close()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if dialErr != nil {
			networkErr = dialErr
			report.Checks = append(report.Checks, doctorCheck{Name: "network", Status: "error", Detail: "Direct TCP connection failed. Check network access and the configured host."})
		} else {
			report.Checks = append(report.Checks, doctorCheck{Name: "network", Status: "ok", Detail: "Direct TCP connection established. TLS, proxy, authentication, and service health were not checked."})
		}
	} else {
		report.Checks = append(report.Checks, doctorCheck{Name: "network", Status: "skipped", Detail: "Use --network to attempt a direct TCP connection."})
	}
	var onlineFailed bool
	if online {
		check, err := probeModels(ctx, command, config, defaults)
		if err != nil {
			return err
		}
		report.Checks = append(report.Checks, check)
		onlineFailed = check.Status != "ok"
	}
	var statusFailed bool
	if status {
		check, checkErr := statusCheck(ctx)
		if checkErr != nil {
			return checkErr
		}
		report.Checks = append(report.Checks, check)
		statusFailed = check.Status == "error"
	}

	err = writeAuthResult(root.Writer, func(out io.Writer) error {
		return writeDoctorReport(ctx, out, format, report)
	})
	if networkErr != nil || onlineFailed || statusFailed {
		message := "Doctor network check failed."
		if onlineFailed {
			message = "Doctor could not confirm model listing. Review the online check."
		}
		if statusFailed {
			if networkErr != nil || onlineFailed {
				message += " Public status is unknown."
			} else {
				message = "Doctor could not confirm public status. Review the status check."
			}
		}

		if err != nil {
			message += " Could not write the report. Check the output file or pipe."
		}
		return &commands.LocalError{Message: message, Cause: errors.Join(networkErr, err)}
	}
	if err != nil {
		return &commands.LocalError{
			Message: "Could not write doctor report. Output may be incomplete. Check the output file or pipe before rerunning.",
			Cause:   err,
		}
	}
	return nil
}

func (report *doctorReport) addMissingCredential(invocation string) {
	detail := "No API credential is configured. Use the same executable with help setup before making API calls."
	if invocation != "" {
		report.setupCommand = invocation + " help setup"
		detail = "No API credential is configured. See " + report.setupCommand + " before making API calls."
	}
	report.Checks = append(report.Checks, doctorCheck{Name: "api_credential", Status: "warning", Detail: detail})
}

// DNS names are case-insensitive. Check the same credential sources as auth status.
func doctorHostContainsCredential(host string, secrets []string) bool {
	// A literal IP bypasses DNS. Short userinfo values can match its digits.
	if net.ParseIP(host) != nil {
		return false
	}
	folded := make([]string, len(secrets))
	for i, secret := range secrets {
		folded[i] = strings.ToLower(secret)
	}
	return request.ContainsCredential(strings.ToLower(host), folded)
}
