package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainSavedProfileCompletion(t *testing.T) {
	env := append(profileProcessEnvironment(t.TempDir()), "OPENAI_CLI_COMPLETION_STATIC_VALUES=1")
	for _, name := range []string{"work", "alpha", "work-2", "private-token", "unsafe$word", "two words"} {
		got := runMainDispatchWithEnv(t, "bash", env, "openai", "profile", "create", name)
		require.Zero(t, got.code, got.stderr)
	}
	env = append(env, "OPENAI_ADMIN_KEY=private-token")
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		t.Run(style, func(t *testing.T) {
			check := func(want string, args ...string) {
				t.Helper()
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, args...)...)
				require.Equal(t, mainDispatchResult{stdout: want}, got, "%q", args)
			}
			check("alpha\nwork\nwork-2\n", "--profile", "")
			prefix := "--profile="
			if style == "bash" {
				prefix = ""
			}
			check(prefix+"work-2\n", "org", "audit", "--profile=work-")
			for _, verb := range []string{"activate", "get", "delete", "set"} {
				check("work\nwork-2\n", "profile", verb, "wo")
			}
			check("", "profile", "set", "work", "wo")
			check("", "profile", "create", "wo")
			check("", "help", "profile", "get", "wo")
			for _, words := range [][]string{{"--admin-api-key", "work", "--profile", "wo"}, {"--profile", "private"}, {"profile", "get", "unsafe"}} {
				got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, words...)...)
				require.Equal(t, mainDispatchResult{code: 11}, got, "%q", words)
			}
		})
	}
}
