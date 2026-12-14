package main

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestMainStartupHelpReturnsWithoutInput(t *testing.T) {
	for _, test := range []struct {
		name  string
		args  []string
		end   string
		usage bool
	}{
		{"bare", nil, "Help needs no API key", false},
		{"long-help", []string{"--help"}, "Help needs no API key", true},
		{"short-help", []string{"-h"}, "Help needs no API key", true},
		{"help-command", []string{"help"}, "Help needs no API key", true},
		{"full-help", []string{"help", "--all"}, "Help needs no API key", true},
		{"nested-help", []string{"models", "--help"}, "Global flags: openai --help", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newUpdateNoticeFixture(t)
			fixture.env["OPENAI_CLI_NO_UPDATE_CHECK"] = "1"
			fixture.env["OPENAI_BASE_URL"] = "not%url"
			before := updateNoticeSnapshot(t, fixture.home)
			// All streams are terminals. The driver sends no keyboard input.
			got := fixture.run(t, "", test.args...)
			if got.code != 0 || got.stderr != "" {
				t.Fatalf("help did not return successfully: %+v", got)
			}
			if !strings.Contains(got.stdout, test.end) || (test.name != "nested-help" && !strings.Contains(got.stdout, "GLOBAL FLAGS")) {
				t.Fatalf("help omitted its reference: %q", got.stdout)
			}
			if test.name == "bare" && !strings.Contains(got.stdout, "What are we making today?") {
				t.Fatalf("bare help omitted the welcome banner: %q", got.stdout)
			}
			plain := strings.ReplaceAll(ansi.Strip(got.stdout), "\r\n", "\n")
			if heading, syntax := strings.Contains(plain, "\nUSAGE\n"), strings.Contains(plain, "[GLOBAL FLAGS] COMMAND"); heading != test.usage || syntax != test.usage {
				t.Fatalf("root usage visibility must be %t: %q", test.usage, plain)
			}
			if test.name != "nested-help" {
				_, examples, found := strings.Cut(plain, "\nSTART HERE\n")
				examples, _, _ = strings.Cut(examples, "\n\n")
				if !found || !strings.Contains(examples, "openai admin") {
					t.Fatalf("missing startup examples: %q", plain)
				}
				for _, command := range []string{"openai auth status", "openai models list", "openai help piping"} {
					if strings.Contains(examples, command) != test.usage {
						t.Errorf("example %q visibility must be %t: %q", command, test.usage, examples)
					}
				}
				if test.name == "bare" && strings.Contains(plain, "\n\nUse the OpenAI API from your terminal.") {
					t.Errorf("unexpected blank row between the banner and introduction")
				}
			}
			for _, marker := range []string{"\x1b[?1049h", "\x1b[?1002h", "\x1b[?1003h", "Space: page", "q: quit"} {
				if strings.Contains(got.stdout, marker) {
					t.Errorf("help captured the terminal with %q", marker)
				}
			}
			assertUpdateNoticeUnchanged(t, fixture, before)
		})
	}
}
