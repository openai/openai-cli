package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMainDoctorReportAndErrors(t *testing.T) {
	for _, endpoint := range []string{"", "http://synthetic.invalid/private"} {
		got := runMainDispatchWithEnv(t, "bash", append(authStatusEnvironment(t), "OPENAI_BASE_URL="+endpoint),
			"openai", "doctor", "--format=json")
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		var diagnostic map[string]string
		require.NoError(t, json.Unmarshal([]byte(got.stderr), &diagnostic))
		require.Contains(t, diagnostic["message"], "OPENAI_BASE_URL")
		require.NotContains(t, got.stderr, "synthetic")
	}

	address := closedDoctorAddress(t)
	env := append(authStatusEnvironment(t), "OPENAI_BASE_URL=http://"+address+"/private")
	for _, flags := range [][]string{nil, {"--format-error=text"}} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "doctor", "--network", "--format=json"}, flags...)...)
		require.Equal(t, 1, got.code)
		var report struct {
			Offline bool
			Checks  []struct{ Name, Status string }
		}
		require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
		require.False(t, report.Offline)
		require.Len(t, report.Checks, 4)
		require.Equal(t, "network", report.Checks[3].Name)
		require.Equal(t, "error", report.Checks[3].Status)
		require.NotContains(t, got.stdout+got.stderr, address)
		if len(flags) == 0 {
			require.JSONEq(t, `{"message":"Doctor network check failed."}`, got.stderr)
		} else {
			require.Equal(t, "Doctor network check failed.\n", got.stderr)
		}
	}
}

func doctorDiagnostic(t *testing.T, format, stderr string) string {
	t.Helper()
	if format == "text" {
		require.False(t, json.Valid([]byte(stderr)))
		return stderr
	}
	var diagnostic map[string]string
	require.NoError(t, json.Unmarshal([]byte(stderr), &diagnostic))
	return diagnostic["message"]
}

func TestMainDoctorErrorInvocationRedaction(t *testing.T) {
	const secret = "synthetic-doctor-admin-key"
	env := append(authStatusEnvironment(t), "OPENAI_ADMIN_KEY="+secret, "GOPROXY=off")
	for _, format := range []string{"text", "json"} {
		for _, arg := range []string{"extra", "--network=invalid"} {
			t.Run(format+"/"+arg, func(t *testing.T) {
				for _, directory := range []string{secret, "safe preview"} {
					path := filepath.Join("synthetic", directory, "openai")
					got := runMainDispatchWithEnv(t, "bash", env, path, "--format-error="+format, "doctor", arg)
					require.Equal(t, 1, got.code)
					require.Empty(t, got.stdout)
					require.NotContains(t, got.stderr, secret)
					message := doctorDiagnostic(t, format, got.stderr)
					require.NotContains(t, message, secret)
					require.Contains(t, message, "doctor --help")
					if directory != secret {
						require.Contains(t, filepath.ToSlash(message), filepath.ToSlash(path))
					}
				}
			})
		}
	}
}

func TestMainDoctorUnparsedCredentialRedaction(t *testing.T) {
	const secret = "synthetic-late-key"
	path := filepath.Join("synthetic", secret, "openai")
	for _, args := range [][]string{
		{"doctor", "--network=invalid", "--admin-api-key=" + secret},
		{"doctor", "--network=invalid", "-H", "Authorization: Bearer " + secret},
		{"doctor", "--network=invalid", "--base-url=https://example.invalid/?token=" + secret},
		{"--debug=invalid", "--admin-api-key", secret, "doctor"},
		{"--debug=invalid", "doctor", "--webhook-secret", secret},
	} {
		got := runMainDispatchWithEnv(t, "bash", authStatusEnvironment(t), append([]string{path, "--format-error=json"}, args...)...)
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, secret)
		message := doctorDiagnostic(t, "json", got.stderr)
		require.Contains(t, message, "doctor --help")
		require.NotContains(t, message, secret)
	}
}

func runDoctorWithClosedOutput(t *testing.T, address string, args ...string) string {
	t.Helper()
	binary, err := os.Executable()
	require.NoError(t, err)
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer writer.Close()
	require.NoError(t, reader.Close())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	argv := append([]string{"-test.run=^TestMainDispatchProcess$", "--", "openai", "doctor"}, args...)
	cmd := exec.CommandContext(ctx, binary, argv...)
	cmd.Env = append(authStatusEnvironment(t), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=http://"+address, "GOPROXY=off")
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = writer, &stderr
	var exit *exec.ExitError
	require.ErrorAs(t, cmd.Run(), &exit)
	require.Equal(t, 1, exit.ExitCode(), stderr.String())
	require.NotContains(t, stderr.String(), address)
	return stderr.String()
}

func TestMainDoctorNetworkFailureWithClosedOutput(t *testing.T) {
	stderr := runDoctorWithClosedOutput(t, closedDoctorAddress(t), "--network", "--format=json")
	message := doctorDiagnostic(t, "json", stderr)
	require.Contains(t, message, "network check failed")
	require.Contains(t, message, "Could not write")
}

func TestMainDoctorClosedOutput(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		t.Run(format, func(t *testing.T) {
			stderr := runDoctorWithClosedOutput(t, "127.0.0.1:1", "--format="+format)
			message := doctorDiagnostic(t, format, stderr)
			require.Contains(t, message, "Could not write doctor report.")
			require.Contains(t, message, "Check the output file or pipe")
			require.NotContains(t, message, "network check failed")
		})
	}
}

func closedDoctorAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}
func TestMainDoctorPublicStatusProxyFailure(t *testing.T) {
	const secret = "synthetic-status-key"
	env := append(authStatusEnvironment(t), "OPENAI_API_KEY="+secret, "HTTPS_PROXY=http://127.0.0.1:0", "NO_PROXY=")
	for _, tc := range []struct {
		name         string
		args         []string
		offline      bool
		code, checks int
	}{
		{"offline", []string{"openai", "doctor", "--format=json"}, true, 0, 4},
		{"status", []string{"openai", "doctor", "--status", "--format=json"}, false, 1, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", env, tc.args...)
			require.Equal(t, tc.code, got.code)
			require.NotContains(t, got.stdout+got.stderr, secret)
			require.NotContains(t, got.stdout+got.stderr, "127.0.0.1")
			var report struct {
				Offline bool
				Checks  []struct{ Name, Status, Reason string }
			}
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &report))
			require.Equal(t, tc.offline, report.Offline)
			require.Len(t, report.Checks, tc.checks)
			if !tc.offline {
				check := report.Checks[4]
				require.Equal(t, "service_status", check.Name)
				require.Equal(t, "error", check.Status)
				require.Equal(t, "unavailable", check.Reason)
			}
		})
	}
}
