package main

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestMainDecisionsEditorRedirects(t *testing.T) {
	server, requests := globalFlagsServer(t, "{}")
	for _, args := range [][]string{{"openai", "decisions"}, {"openai", "decisions", "--help"}, {"openai", "help", "decisions"}} {
		result := runMainDispatchWithEnv(t, "bash", globalFlagsEnv(server), args...)
		require.Zero(t, result.code, result.stderr)
		require.Contains(t, result.stdout, "create")
		require.Contains(t, result.stdout, "edit")
		require.NotContains(t, result.stdout, "\x1b[")
	}
	for _, flags := range [][]string{{}, {"--request-file", "-"}, {"--format", "json"}, {"--debug"}, {"--raw-output"}, {"--quiet"}} {
		result := runMainDispatchWithEnv(t, "bash", globalFlagsEnv(server), append([]string{"openai", "decisions", "edit"}, flags...)...)
		require.NotZero(t, result.code)
		require.Empty(t, result.stdout)
		require.Contains(t, result.stderr, "decisions create")
	}
	require.Empty(t, requests)
}
