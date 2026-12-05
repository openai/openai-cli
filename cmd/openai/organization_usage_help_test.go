package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainOrganizationUsageCompletionWindowHelp(t *testing.T) {
	for _, command := range []string{"completions", "costs"} {
		t.Run(command, func(t *testing.T) {
			got := runMainDispatch(t, "bash", "openai", "admin", "organization", "usage", command, "-h", "--group-by")
			require.Zero(t, got.code, got.stderr)
			for _, value := range []string{"completion_window", "2h", "8h", "unlabeled"} {
				require.Contains(t, got.stdout, value)
			}
		})
	}
}
