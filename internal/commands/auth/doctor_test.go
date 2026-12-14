package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func doctorTestOptions(cmd *cli.Command) []option.RequestOption {
	return request.DefaultOptions(cmd, "test")
}

func doctorTestEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OPENAI_PROFILE", "")
	authStatusTestEnvironment(t, nil)
}

func TestDoctorOfflineAndRedaction(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_API_KEY", "synthetic-secret")
	t.Setenv("OPENAI_BASE_URL", "http://user:synthetic-secret@127.0.0.1:1234/private?token=synthetic-secret")
	var out bytes.Buffer
	root := authStatusTestRoot(&out)
	RegisterDoctor(root, doctorTestOptions)
	require.NoError(t, root.Run(context.Background(), []string{"openai", "doctor", "--format", "json"}))
	require.NotContains(t, out.String(), "synthetic-secret")
	require.NotContains(t, out.String(), "127.0.0.1")
	var report doctorReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.True(t, report.Offline)
	require.Equal(t, "ok", report.Checks[0].Status)
	require.Equal(t, "ok", report.Checks[1].Status)
	require.Equal(t, "warning", report.Checks[2].Status)
	require.Equal(t, "skipped", report.Checks[3].Status)
}

func TestDoctorNetworkIsOptInAndSendsNoData(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_API_KEY", "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	t.Setenv("OPENAI_BASE_URL", "http://"+listener.Addr().String()+"/v1/")
	var out bytes.Buffer
	root := authStatusTestRoot(&out)
	RegisterDoctor(root, doctorTestOptions)
	require.NoError(t, root.Run(context.Background(), []string{"openai", "doctor"}))
	tcp := listener.(*net.TCPListener)
	require.NoError(t, tcp.SetDeadline(time.Now().Add(100*time.Millisecond)))
	_, err = listener.Accept()
	require.Error(t, err)
	netErr, ok := err.(net.Error)
	require.True(t, ok && netErr.Timeout())
	require.NoError(t, tcp.SetDeadline(time.Now().Add(5*time.Second)))
	out.Reset()
	root = authStatusTestRoot(&out)
	RegisterDoctor(root, doctorTestOptions)
	require.NoError(t, root.Run(context.Background(), []string{"openai", "doctor", "--network", "--format", "json"}))
	var report doctorReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.False(t, report.Offline)
	require.Equal(t, "warning", report.Checks[1].Status)
	require.Equal(t, "ok", report.Checks[3].Status)
	conn, err := listener.Accept()
	require.NoError(t, err)
	defer conn.Close()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(time.Second)))
	data, err := io.ReadAll(conn)
	require.NoError(t, err)
	require.Empty(t, data)
}

func TestDoctorNetworkFailureAndValidation(t *testing.T) {
	doctorTestEnv(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := listener.Addr().String()
	require.NoError(t, listener.Close())
	t.Setenv("OPENAI_BASE_URL", "http://"+addr+"/")
	var out bytes.Buffer
	root := authStatusTestRoot(&out)
	RegisterDoctor(root, doctorTestOptions)
	err = root.Run(context.Background(), []string{"openai", "doctor", "--network", "--format", "json"})
	require.Error(t, err)
	var report doctorReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Equal(t, "error", report.Checks[3].Status)
	require.NotContains(t, out.String(), addr)
	for _, args := range [][]string{{"doctor", "synthetic-secret"}, {"doctor", "--format", "yaml"}, {"doctor", "--raw-output"}, {"doctor", "--transform=synthetic-secret"}} {
		out.Reset()
		root = authStatusTestRoot(&out)
		RegisterDoctor(root, doctorTestOptions)
		err = root.Run(context.Background(), append([]string{"openai"}, args...))
		require.Error(t, err)
		require.NotContains(t, err.Error(), "synthetic-secret")
		require.Empty(t, out.String())
	}
	t.Setenv("OPENAI_BASE_URL", "synthetic-secret")
	root = authStatusTestRoot(io.Discard)
	RegisterDoctor(root, doctorTestOptions)
	err = root.Run(context.Background(), []string{"openai", "doctor"})
	require.Error(t, err)
	require.NotContains(t, err.Error(), "synthetic-secret")
}

func TestDoctorWriterAndCancellation(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_BASE_URL", "https://api.openai.com/v1/")
	failure := errors.New("synthetic private output path")
	root := authStatusTestRoot(authStatusFailWriter{err: failure})
	RegisterDoctor(root, doctorTestOptions)
	err := root.Run(t.Context(), []string{"openai", "doctor"})
	require.ErrorIs(t, err, failure)
	require.ErrorContains(t, err, "Could not write doctor report.")
	require.NotContains(t, err.Error(), failure.Error())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	root = authStatusTestRoot(io.Discard)
	RegisterDoctor(root, doctorTestOptions)
	require.ErrorIs(t, root.Command("doctor").Action(ctx, root.Command("doctor")), context.Canceled)
}

func TestDoctorNetworkUsesBaseURLFlag(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:0/")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer listener.Close()
	base := "http://user:synthetic-secret@" + listener.Addr().String() + "/private?token=synthetic-secret"
	var out bytes.Buffer
	root := authStatusTestRoot(&out)
	RegisterDoctor(root, doctorTestOptions)
	require.NoError(t, root.Run(context.Background(), []string{"openai", "--base-url", base, "doctor", "--network", "--format", "json"}))
	require.NotContains(t, out.String(), "synthetic-secret")
	var report doctorReport
	require.NoError(t, json.Unmarshal(out.Bytes(), &report))
	require.Equal(t, "warning", report.Checks[2].Status)
	require.Equal(t, "ok", report.Checks[3].Status)
}

func TestDoctorTerminalPresentation(t *testing.T) {
	report := doctorReport{Offline: true, Checks: []doctorCheck{
		{Name: "configuration", Status: "ok"},
	}}
	report.addMissingCredential("openai")
	report.Checks = append(report.Checks, doctorCheck{Name: "transport", Status: "ok"}, doctorCheck{Name: "network", Status: "skipped"})
	plain := renderDoctorTerminal(report, listview.NewStyle(colorprofile.NoTTY, true), 100)
	require.Equal(t, "Local doctor  offline\n\n"+
		"  Configuration   ok       Profile and base URL resolved.\n"+
		"  API credential  warning  Not configured.\n"+
		"  Transport       ok       HTTPS\n"+
		"  Network         skipped  Add --network for a direct TCP check.\n\n"+
		"Set up your API key\n  openai help setup\n", plain)
	require.NotContains(t, plain, "\x1b")
	colored := renderDoctorTerminal(report, listview.NewStyle(colorprofile.ANSI256, true), 100)
	require.Contains(t, colored, "\x1b[")
	require.Equal(t, plain, ansi.Strip(colored))
}

func TestDoctorTerminalNetworkResults(t *testing.T) {
	for status, want := range map[string]string{
		"ok":    "TCP connected. No HTTP, TLS, proxy, authentication, or service health checks.",
		"error": "TCP connection failed. Check the host and network access.",
	} {
		report := doctorReport{Checks: []doctorCheck{
			{Name: "api_credential", Status: "ok"},
			{Name: "transport", Status: "warning"},
			{Name: "network", Status: status},
		}}
		for _, width := range []int{24, 40, 63, 64, 80} {
			view := renderDoctorTerminal(report, listview.NewStyle(colorprofile.ANSI256, true), width)
			for line := range strings.SplitSeq(view, "\n") {
				require.LessOrEqual(t, ansi.StringWidth(line), width)
			}
			words := strings.Join(strings.Fields(ansi.Strip(view)), " ")
			require.Contains(t, words, "Local doctor direct TCP")
			require.Contains(t, words, "Configured but not verified.")
			require.Contains(t, words, "HTTP on a local endpoint.")
			require.Contains(t, words, status+" "+want)
			require.NotContains(t, words, "help setup")
		}
	}
}

// Exercise flag parsing with a recording dialer. No default or rejected address
// may reach a real resolver, even when a regression makes the check fail.
func TestDoctorEffectiveEndpoint(t *testing.T) {
	const local = "http://127.0.0.1:1234/v1/"
	for _, tc := range []struct {
		name             string
		env              map[string]string
		args             []string
		address, failure string
	}{
		{name: "unset", address: "api.openai.com:443"},
		{name: "empty", env: map[string]string{"OPENAI_BASE_URL": ""}, failure: "OPENAI_BASE_URL is empty"},
		{name: "both empty", env: map[string]string{"OPENAI_BASE_URL": ""}, args: []string{"--base-url="}, failure: "OPENAI_BASE_URL is empty"},
		{name: "override empty", env: map[string]string{"OPENAI_BASE_URL": ""}, args: []string{"--base-url=" + local}, address: "127.0.0.1:1234"},
		{name: "empty flag", env: map[string]string{"OPENAI_BASE_URL": local}, args: []string{"--base-url="}, address: "127.0.0.1:1234"},
		{name: "remote HTTP", env: map[string]string{"OPENAI_BASE_URL": "http://synthetic.invalid/"}, failure: "must use HTTPS"},
		{name: "credential in host", env: map[string]string{"OPENAI_BASE_URL": "https://synthetic-secret.invalid", "OPENAI_API_KEY": "synthetic-secret"}, failure: "hostname contains a credential"},
		{name: "overridden credential", env: map[string]string{"OPENAI_ADMIN_KEY": "Synthetic-Secret "}, args: []string{"--admin-api-key=", "--base-url=https://prefix-synthetic-secret.invalid/"}, failure: "hostname contains a credential"},
		{name: "authorization header", env: map[string]string{"OPENAI_BASE_URL": "https://synthetic-secret.invalid"}, args: []string{"-H", "Authorization: Bearer synthetic-secret"}, failure: "hostname contains a credential"},
		{name: "numeric userinfo", args: []string{"--base-url=http://1:2@127.0.0.1/v1"}, address: "127.0.0.1:80"},
		{name: "private path and userinfo on DNS name", env: map[string]string{"OPENAI_API_KEY": "synthetic-secret"}, args: []string{"--base-url=https://user:synthetic-secret@service.invalid/synthetic-secret?token=synthetic-secret"}, address: "service.invalid:443"},
		{name: "credentials outside host", env: map[string]string{"OPENAI_API_KEY": "synthetic-secret"}, args: []string{"--base-url=http://user:synthetic-secret@127.0.0.1/synthetic-secret?token=synthetic-secret"}, address: "127.0.0.1:80"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doctorTestEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			var out bytes.Buffer
			root := authStatusTestRoot(&out)
			RegisterDoctor(root, doctorTestOptions)
			var attempts []string
			dial := func(_ context.Context, network, address string) (net.Conn, error) {
				require.Equal(t, "tcp", network)
				attempts = append(attempts, address)
				conn, peer := net.Pipe()
				peer.Close()
				return conn, nil
			}
			root.Command("doctor").Action = func(ctx context.Context, cmd *cli.Command) error {
				return runDoctor(ctx, cmd, dial, doctorTestOptions)
			}
			err := root.Run(t.Context(), append([]string{"openai", "doctor", "--network", "--format=json"}, tc.args...))
			if tc.failure != "" {
				require.ErrorContains(t, err, tc.failure)
				require.NotContains(t, err.Error(), "synthetic")
				require.Empty(t, out.String())
				require.Empty(t, attempts)
				return
			}
			require.NoError(t, err)
			require.Equal(t, []string{tc.address}, attempts)
			require.NotContains(t, out.String(), "synthetic")
		})
	}
}

func TestDoctorRetainsNetworkAndOutputFailures(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1234/")
	dialErr := errors.New("synthetic private address")
	writeErr := errors.New("broken pipe: synthetic private file")
	for _, format := range []string{"text", "json"} {
		root := authStatusTestRoot(authStatusFailWriter{err: writeErr})
		RegisterDoctor(root, doctorTestOptions)
		root.Command("doctor").Action = func(ctx context.Context, cmd *cli.Command) error {
			return runDoctor(ctx, cmd, func(context.Context, string, string) (net.Conn, error) {
				return nil, dialErr
			}, doctorTestOptions)
		}
		err := root.Run(t.Context(), []string{"openai", "doctor", "--network", "--format", format})
		require.ErrorIs(t, err, dialErr)
		require.ErrorIs(t, err, writeErr)
		require.False(t, output.IsBrokenPipe(err))
		require.ErrorContains(t, err, "network check failed")
		require.ErrorContains(t, err, "Could not write")
		require.NotContains(t, err.Error(), "synthetic")
	}
}

func TestDoctorRecoveryAndAdaptiveLayout(t *testing.T) {
	doctorTestEnv(t)
	const invocation = "'/my CLI/preview'"
	report := doctorReport{setupCommand: invocation + " help setup"}
	for _, format := range []string{"auto", "text", "json"} {
		var out bytes.Buffer
		root := authStatusTestRoot(&out)
		RegisterDoctor(root, doctorTestOptions)
		root.Metadata = map[string]any{"help-invocation": invocation}
		require.NoError(t, root.Run(t.Context(), []string{"openai", "doctor", "--format", format}))
		require.Contains(t, out.String(), invocation+" help setup")
		require.NotContains(t, out.String(), "openai help setup")
		if format == "json" {
			require.NoError(t, json.Unmarshal(out.Bytes(), &report))
		} else {
			require.Equal(t, "configuration: ok - Local profile and base URL configuration resolved.\n"+
				"api_credential: warning - No API credential is configured. See "+invocation+" help setup before making API calls.\n"+
				"transport: ok - The configured base URL uses HTTPS.\n"+
				"network: skipped - Use --network to attempt a direct TCP connection.\n"+
				"Profile source: OPENAI_PROFILE (empty)\nBase URL source: default\nAPI credential source: unset\n"+
				"Organization source: unset\nProject source: unset\n", out.String())
		}
	}
	for _, width := range []int{24, 40, 60, 63, 64, 71, 72, 80, 120} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			for _, profile := range []colorprofile.Profile{colorprofile.NoTTY, colorprofile.ANSI256} {
				view := renderDoctorTerminal(report, listview.NewStyle(profile, true), width)
				for line := range strings.SplitSeq(view, "\n") {
					if line == invocation+" help setup" {
						continue // Only the intact command can exceed the terminal width.
					}
					require.LessOrEqual(t, ansi.StringWidth(line), width, "%q", line)
				}
				words := strings.Join(strings.Fields(ansi.Strip(view)), " ")
				require.Contains(t, words, "warning Not configured.")
				require.Contains(t, words, "Set up your API key")
				require.Contains(t, view, invocation+" help setup\n")
			}
		})
	}
}

func TestDoctorTerminalPreservesSetupCommandBytes(t *testing.T) {
	var hidden doctorReport
	hidden.addMissingCredential("")
	view := renderDoctorTerminal(hidden, listview.Style{}, 40)
	require.Contains(t, strings.Join(strings.Fields(view), " "), "same executable with help setup")
	require.NotContains(t, view, "openai help setup")

	const invocation = "'/my CLI directory/current  preview/bin/openai'"
	var report doctorReport
	report.addMissingCredential(invocation)
	for _, width := range []int{24, 40, 80, 120} {
		view := renderDoctorTerminal(report, listview.NewStyle(colorprofile.ANSI256, true), width)
		var commands []string
		for line := range strings.SplitSeq(view, "\n") {
			if strings.Contains(line, "openai") {
				commands = append(commands, strings.TrimLeft(line, " "))
			}
		}
		require.Equal(t, []string{invocation + " help setup"}, commands, "width %d", width)
	}
}

func TestDoctorRecoveryHidesCredentialsBeforeShellQuoting(t *testing.T) {
	doctorTestEnv(t)
	t.Setenv("OPENAI_ADMIN_KEY", "synthetic'private")
	for _, args := range [][]string{{"openai", "doctor"}, {"openai", "doctor", "extra"}} {
		var out bytes.Buffer
		root := authStatusTestRoot(&out)
		RegisterDoctor(root, doctorTestOptions)
		root.Metadata = map[string]any{"help-recovery-path": "/synthetic'private/openai"}
		err := root.Run(t.Context(), args)
		if len(args) > 2 {
			require.ErrorContains(t, err, "same executable with doctor --help")
			require.NotContains(t, err.Error(), "synthetic")
		} else {
			require.NoError(t, err)
			require.Contains(t, out.String(), "same executable with help setup")
			require.NotContains(t, out.String(), "synthetic")
		}
	}
}

func TestDoctorRecoveryPreservesExplicitPath(t *testing.T) {
	doctorTestEnv(t)
	for _, args := range [][]string{{"openai", "doctor"}, {"openai", "doctor", "extra"}} {
		var out bytes.Buffer
		root := authStatusTestRoot(&out)
		RegisterDoctor(root, doctorTestOptions)
		root.Metadata = map[string]any{"help-invocation": "openai", "help-recovery-path": "/my CLI/preview"}
		err := root.Run(t.Context(), args)
		if len(args) > 2 {
			require.ErrorContains(t, err, "/my CLI/preview")
			require.ErrorContains(t, err, "doctor --help")
		} else {
			require.NoError(t, err)
			require.Contains(t, out.String(), "/my CLI/preview")
			require.Contains(t, out.String(), "help setup")
		}
	}
}
func TestDoctorPublicStatusIntegration(t *testing.T) {
	tests := []struct {
		name             string
		args             []string
		status           string
		wantCalls        int
		offline, wantErr bool
	}{
		{"offline", []string{"openai", "doctor", "--format", "json"}, "", 0, true, false},
		{"status ok", []string{"openai", "doctor", "--status", "--format", "json"}, "ok", 1, false, false},
		{"status warning", []string{"openai", "doctor", "--status", "--format", "json"}, "warning", 1, false, false},
		{"status unknown", []string{"openai", "doctor", "--status", "--format", "json"}, "error", 1, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			doctorTestEnv(t)
			t.Setenv("OPENAI_API_KEY", "synthetic-secret")
			var out bytes.Buffer
			root := authStatusTestRoot(&out)
			RegisterDoctor(root, doctorTestOptions)
			calls := 0
			root.Command("doctor").Action = func(ctx context.Context, cmd *cli.Command) error {
				dial := func(context.Context, string, string) (net.Conn, error) {
					t.Fatal("unexpected TCP dial")
					return nil, nil
				}
				status := func(context.Context) (doctorCheck, error) {
					calls++
					return doctorCheck{Name: "service_status", Status: tc.status, Detail: "synthetic"}, nil
				}
				return runDoctorWithStatus(ctx, cmd, dial, doctorTestOptions, status)
			}
			err := root.Run(context.Background(), tc.args)
			if tc.wantErr {
				require.ErrorContains(t, err, "public status")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantCalls, calls)
			require.NotContains(t, out.String(), "synthetic-secret")
			var report doctorReport
			require.NoError(t, json.Unmarshal(out.Bytes(), &report))
			require.Equal(t, tc.offline, report.Offline)
			found := false
			for _, check := range report.Checks {
				if check.Name == "service_status" {
					found = true
					require.Equal(t, tc.status, check.Status)
				}
			}
			require.Equal(t, tc.wantCalls > 0, found)
		})
	}
}

func TestDoctorTerminalPublicStatusModes(t *testing.T) {
	cases := []struct {
		name    string
		checks  []doctorCheck
		heading string
	}{
		{"status", []doctorCheck{{Name: "network", Status: "skipped"}, {Name: "service_status", Status: "ok", Detail: "No events reported."}}, "Doctor public status"},
		{"tcp and status", []doctorCheck{{Name: "network", Status: "ok"}, {Name: "service_status", Status: "warning", Detail: "Events reported."}}, "Doctor direct TCP + public status"},
		{"online and status", []doctorCheck{{Name: "network", Status: "skipped"}, {Name: "online", Status: "skipped"}, {Name: "service_status", Status: "error", Detail: "Public status is unknown."}}, "Doctor online + public status"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report := doctorReport{Checks: tc.checks}
			for _, width := range []int{24, 40, 80} {
				view := renderDoctorTerminal(report, listview.NewStyle(colorprofile.ANSI256, true), width)
				for line := range strings.SplitSeq(view, "\n") {
					require.LessOrEqual(t, ansi.StringWidth(line), width)
				}
				words := strings.Join(strings.Fields(ansi.Strip(view)), " ")
				require.Contains(t, words, tc.heading)
				require.Contains(t, words, "Public status")
				require.NotContains(t, words, "service_status")
			}
		})
	}
}
func TestDoctorTerminalEmphasisHierarchy(t *testing.T) {
	report := doctorReport{Offline: true, Sources: doctorSources{BaseURL: doctorSource{Source: "default"}}, Checks: []doctorCheck{{Name: "configuration", Status: "ok"}}}
	report.addMissingCredential("openai")
	for _, width := range []int{24, 80} {
		for _, style := range []listview.Style{listview.NewHeadingStyle(colorprofile.ANSI256, ""), listview.NewStyle(colorprofile.ANSI256, true)} {
			view := renderDoctorTerminal(report, style, width)
			require.Contains(t, view, style.Label("Local doctor"))
			require.Contains(t, view, style.Label("Sources"))
			require.Contains(t, view, style.Label("Set up your API key"))
			require.NotContains(t, view, style.Label("Configuration"))
			require.NotContains(t, view, style.Label(fmt.Sprintf("%-*s", 14, "Configuration")))
			require.NotContains(t, view, style.Label("Profile"))
			require.Contains(t, view, "  Profile: ")
		}
	}
}

func TestDoctorTerminalUnknownHintHeadings(t *testing.T) {
	report := doctorReport{Offline: true, Sources: doctorSources{BaseURL: doctorSource{Source: "default"}}, Checks: []doctorCheck{{Name: "configuration", Status: "ok"}}}
	report.addMissingCredential("openai")
	view := renderDoctorTerminal(report, listview.NewHeadingStyle(colorprofile.TrueColor, ""), 80)
	for _, heading := range []string{"Local doctor", "Sources", "Set up your API key"} {
		require.Contains(t, view, "\x1b[38;2;138;168;255m"+heading+"\x1b[m")
	}
	require.NotContains(t, view, "\x1b[38;2;138;168;255mConfiguration")
	require.Contains(t, view, "Configuration")
	require.Equal(t, renderDoctorTerminal(report, listview.Style{}, 80), ansi.Strip(view))
}
