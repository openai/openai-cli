package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainDoctorOutputHelp(t *testing.T) {
	help := func(args ...string) string {
		t.Helper()
		got := runMainDispatch(t, "bash", append([]string{"openai"}, args...)...)
		require.Zero(t, got.code, "%s", got.stderr)
		require.Empty(t, got.stderr)
		return strings.Join(strings.Fields(got.stdout), " ")
	}
	full := help("help", "--all", "doctor")
	compact := help("doctor", "--help")
	require.Equal(t, compact, help("help", "doctor"))
	require.Contains(t, compact, "openai doctor [FLAGS]")
	require.Contains(t, compact, "--status")
	require.Contains(t, compact, "FULL REFERENCE openai help --all doctor")
	require.Contains(t, compact, "FLAGS --network Try a direct TCP connection")
	require.Contains(t, compact, "No HTTP, authentication, or service health checks.")
	require.NotContains(t, compact, "Configuration errors")
	require.NotContains(t, compact, "Unsupported for this command")
	require.Contains(t, full, "Configuration errors produce no report.")
	require.Contains(t, full, "exit status 1")
	require.Contains(t, full, "$ openai doctor --network")
	require.Contains(t, full, "$ openai doctor --online")
	for _, page := range []string{compact, full} {
		require.Contains(t, page, "offline by default")
		require.NotContains(t, page, "never verifies credentials")
		require.Contains(t, page, "$ openai doctor --format json")
		require.Contains(t, page, "GET /models")
		require.Contains(t, page, "API credential")
	}
	for _, page := range []string{full, help("doctor", "-h", "--online")} {
		for _, text := range []string{"GET /models", "API credential", "five-second timeout", "redirect", "--network", "inference", "quota"} {
			require.Contains(t, page, text)
		}
	}
	for _, page := range []string{full, help("doctor", "-h", "--network")} {
		require.Contains(t, page, "direct TCP connection")
		require.Contains(t, page, "three-second timeout")
		require.Contains(t, page, "bypasses proxies")
		require.Contains(t, page, "no HTTP request")
		require.Contains(t, page, "does not check TLS, authentication, or service health")
	}
	format := help("doctor", "-h", "--format")
	for _, page := range []string{full, format} {
		require.Contains(t, page, "JSON on stderr")
		require.Contains(t, page, "--format-error")
	}
	for _, page := range []string{compact, full, format} {
		require.Contains(t, page, "--format auto, text, or json")
		require.NotContains(t, page, "jsonl")
		require.NotContains(t, page, "yaml")
	}
	require.Contains(t, help("doctor", "-h", "--format-error"), "jsonl")
	require.Contains(t, help("doctor", "-h", "--debug"), "suppresses HTTP debug logs")
	_, index, ok := strings.Cut(full, "GLOBAL FLAGS ")
	require.True(t, ok)
	available, rejected, ok := strings.Cut(index, "Unsupported for this command ")
	require.True(t, ok, "full help must distinguish rejected global flags")
	rejected, _, ok = strings.Cut(rejected, " Run $ ")
	require.True(t, ok)
	unsupported := []string{"--transform", "--raw-output", "-r"}
	require.ElementsMatch(t, unsupported, strings.Fields(strings.ReplaceAll(rejected, ",", "")))
	offered := strings.Fields(strings.ReplaceAll(available, ",", ""))
	completion := runMainDispatch(t, "bash", mainCompletionArgs("bash", "doctor", "-")...)
	require.Zero(t, completion.code)
	require.Empty(t, completion.stderr)
	require.Contains(t, strings.Fields(completion.stdout), "--network")
	require.Contains(t, strings.Fields(completion.stdout), "--online")
	for _, flags := range [][]string{offered, strings.Fields(completion.stdout)} {
		require.Contains(t, flags, "--format")
		require.Contains(t, flags, "--format-error")
		require.Contains(t, flags, "--transform-error")
		for _, flag := range unsupported {
			require.NotContains(t, flags, flag)
		}
	}
	for _, flag := range unsupported {
		require.NotContains(t, compact, flag)
		targeted := help("doctor", "-h", flag)
		require.Contains(t, targeted, flag)
		require.Contains(t, targeted, "Doctor does not support --transform or --raw-output.")
		require.NotContains(t, targeted, "Default:")
		require.NotContains(t, targeted, "--transform=")
	}
}

func TestMainDoctorUnsupportedFlagsStayScoped(t *testing.T) {
	for _, path := range [][]string{{"models", "list"}, {"tokenizer", "count"}} {
		full := runMainDispatch(t, "bash", append([]string{"openai", "help", "--all"}, path...)...)
		require.Zero(t, full.code, full.stderr)
		require.Empty(t, full.stderr)
		require.NotContains(t, full.stdout, "Unsupported for this command")
		names := fullHelpFlagNames(full.stdout)
		for _, flag := range []string{"--transform", "--raw-output", "-r"} {
			require.True(t, names[flag], "%v lost %s", path, flag)
			targeted := runMainDispatch(t, "bash", "openai", path[0], path[1], "-h", flag)
			require.Zero(t, targeted.code, targeted.stderr)
			require.NotContains(t, targeted.stdout, "does not support")
			require.Contains(t, targeted.stdout, flag)
		}
	}
}

func TestMainDoctorRejectsUnsupportedFlagsBeforeProbe(t *testing.T) {
	server, requests := localUtilitiesRequestTrap(t)
	env := append(authStatusEnvironment(t), "OPENAI_BASE_URL="+server.URL, "OPENAI_API_KEY=synthetic-doctor-help")
	for _, flag := range []string{"--transform", "--raw-output", "-r"} {
		args := []string{flag}
		if flag == "--transform" {
			args = append(args, "synthetic-private-expression")
		}
		for _, argv := range [][]string{
			append([]string{"openai", "doctor", "--online"}, args...),
			append(append([]string{"openai"}, args...), "doctor", "--online"),
		} {
			got := runMainDispatchWithEnv(t, "bash", env, argv...)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "Doctor does not support --transform or --raw-output.")
			require.NotContains(t, got.stderr, "synthetic")
			require.Zero(t, requests.Load())
		}
	}
}

func TestMainDoctorOnlineHelpStaysOffline(t *testing.T) {
	server, requests := localUtilitiesRequestTrap(t)
	env := append(authStatusEnvironment(t), "OPENAI_BASE_URL="+server.URL, "OPENAI_API_KEY=synthetic-doctor-help")
	for _, args := range [][]string{{"--online", "--help"}, {"-h", "--online"}} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "doctor"}, args...)...)
		require.Zero(t, got.code, "%s", got.stderr)
		require.Empty(t, got.stderr)
		require.Contains(t, got.stdout, "GET /models")
		require.NotContains(t, got.stdout, server.URL)
		require.NotContains(t, got.stdout, "synthetic-doctor-help")
		require.Zero(t, requests.Load())
	}
}

func TestMainDoctorInvalidFormatGuidance(t *testing.T) {
	for _, args := range [][]string{
		{"doctor", "--format=invalid"},
		{"--format=invalid", "doctor"},
		{"--format=invalid", "doctor", "--help"},
		{"--format=invalid", "--help=false", "doctor"},
		{"--format", "invalid", "--project", "synthetic", "doctor"},
		{"--format=invalid", "--", "doctor"},
	} {
		got := runMainDispatch(t, "bash", append([]string{"openai"}, args...)...)
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.Equal(t, "Doctor supports --format auto, text, or json.\n", got.stderr, "%q", args)
	}
	got := runMainDispatch(t, "bash", "openai", "--format-error=json", "--format=invalid", "doctor")
	require.Equal(t, 1, got.code)
	require.Empty(t, got.stdout)
	require.JSONEq(t, `{"message":"Doctor supports --format auto, text, or json."}`, got.stderr)
	for _, args := range [][]string{
		{"doctor", "--format-error=invalid"},
		{"--format-error=invalid", "doctor"},
		{"models", "list", "--format=invalid"},
		{"--format=invalid", "--project", "doctor", "models", "list"},
		{"--format", "doctor", "models", "list"},
	} {
		got := runMainDispatch(t, "bash", append([]string{"openai"}, args...)...)
		require.Equal(t, 1, got.code)
		require.Contains(t, got.stderr, "yaml", "%q", args)
	}
}
