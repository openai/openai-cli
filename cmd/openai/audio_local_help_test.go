package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainAudioHelpGroupsWorkflows(t *testing.T) {
	for _, args := range [][]string{
		{"openai", "audio"},
		{"openai", "audio", "--help"},
		{"openai", "help", "--all", "audio"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "zsh", []string{"OPENAI_BASE_URL=invalid-audio-help-url"}, args...)
			require.Zero(t, got.code, got.stderr)
			require.Empty(t, got.stderr)
			for _, section := range []struct {
				heading string
				actions []string
			}{
				{"ACTIONS", []string{"speak", "transcribe", "translate", "translate-live"}},
				{"RECORDINGS", []string{"history", "inspect", "play", "export"}},
				{"REFERENCE", []string{"licenses"}},
				{"CUSTOM VOICES", []string{"voices", "voice-consents"}},
			} {
				names := fullHelpCommandNames(got.stdout, map[string]bool{section.heading: true})
				require.Equal(t, section.actions, names, got.stdout)
			}
			require.Less(t, strings.Index(got.stdout, "\nACTIONS\n"), strings.Index(got.stdout, "\nRECORDINGS\n"))
			require.Less(t, strings.Index(got.stdout, "\nACTIONS\n"), strings.Index(got.stdout, "\nCUSTOM VOICES\n"))
		})
	}
}

func TestMainAudioLocalHelpScopesOutput(t *testing.T) {
	for _, tc := range []struct{ name, option string }{
		{"licenses", "--transform licenses --raw-output"},
		{"history", "--format json"},
		{"inspect", "--format json"},
		{"play", "--format-error json"},
		{"export", "--quiet"},
	} {
		for _, full := range []bool{false, true} {
			args := []string{"openai", "audio", tc.name, "--help"}
			if full {
				args = []string{"openai", "help", "--all", "audio", tc.name}
			}
			got := runMainDispatch(t, "zsh", args...)
			if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, tc.option) ||
				strings.Contains(got.stdout, "Key setup:") || strings.Contains(got.stdout, "--api-key") != full {
				t.Errorf("%v: unexpected local help: %+v", args, got)
			}
			wantDescription := "Uses local audio history without API requests."
			if tc.name == "licenses" {
				wantDescription = "Prints the embedded dependency notice"
			}
			if !strings.Contains(got.stdout, wantDescription) {
				t.Errorf("%v: local description missing", args)
			}
		}
	}
}
