package cli_test

import (
	"fmt"
	"github.com/openai/openai-cli/generated/commands"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"
)

func findCommand(t *testing.T, path ...string) *cli.Command {
	t.Helper()
	command := commands.Command
	for _, name := range path {
		var next *cli.Command
		for _, sub := range command.Commands {
			if sub.Name == name {
				next = sub
			}
		}
		if next == nil {
			t.Fatalf("command %q not found under %q", name, command.Name)
		}
		command = next
	}
	return command
}

// editDistance is the optimal string alignment distance: each insertion,
// deletion, substitution, or adjacent transposition costs one.
func editDistance(a, b string) int {
	d := make([][]int, len(a)+1)
	for i := range d {
		d[i] = make([]int, len(b)+1)
		d[i][0] = i
	}
	for j := range d[0] {
		d[0][j] = j
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			d[i][j] = min(d[i-1][j]+1, d[i][j-1]+1, d[i-1][j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				d[i][j] = min(d[i][j], d[i-2][j-2]+1)
			}
		}
	}
	return d[len(a)][len(b)]
}

// Parent links are only set once the command tree runs, so these suggestions
// name the matched command alone; cmd/openai checks the full "openai ..." form.
func TestSuggestCommandRealTree(t *testing.T) {
	tests := []struct {
		path     []string
		provided string
		want     string
	}{
		{[]string{"files"}, "gt", "get"},
		{[]string{"files"}, "gte", "get"},
		{[]string{"files"}, "egt", "get"},
		{[]string{"files"}, "GT", "get"},
		{[]string{"admin:organization:external-storage"}, "valdate", "validate"},
		{[]string{"files"}, "zzz", ""},
		{[]string{"responses"}, "zzzzz", ""},
		{[]string{"models"}, "ls", "list"},
		{[]string{"files"}, "dlete", "delete"},
		// Both are one edit away; the higher jaro-winkler score wins.
		{[]string{"admin:organization:certificates"}, "dactivate", "deactivate"},
		{nil, "hi", ""},
		{nil, "RESPONSES", "responses"},
		{nil, "respones", "responses"},
		{nil, "chat:completion", "chat:completions"},
		{nil, "comp", "completions"},
		// Jaro-winkler alone prefers admin:organization:spend-alerts here.
		{nil, "admin:prganization:roles", "admin:organization:roles"},
		{nil, "version", ""},
		{nil, "totallybogus", ""},
	}
	for _, tc := range tests {
		t.Run(strings.Join(append(tc.path, tc.provided), " "), func(t *testing.T) {
			want := ""
			if tc.want != "" {
				want = fmt.Sprintf("The closest command is '%s'.", tc.want)
			}
			if got := cli.SuggestCommand(findCommand(t, tc.path...).Commands, tc.provided); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
}

func TestSuggestCommandOmitsRetiredModelDeletion(t *testing.T) {
	for _, typo := range []string{"delete", "lete", "delet"} {
		if got := cli.SuggestCommand(findCommand(t, "models").Commands, typo); strings.Contains(got, "delete") {
			t.Errorf("retired model deletion suggested for %q: %q", typo, got)
		}
	}
}

// Every command in the real tree keeps its suggestion for a dropped or swapped
// character or for all-caps input, unless the typo is as close to a sibling.
func TestSuggestCommandRealTreeSingleEdits(t *testing.T) {
	var visit func(parent *cli.Command)
	visit = func(parent *cli.Command) {
		for _, command := range parent.Commands {
			name := command.Name
			typos := []string{strings.ToUpper(name)}
			for i := range name {
				typos = append(typos, name[:i]+name[i+1:])
				if i+1 < len(name) {
					typos = append(typos, name[:i]+name[i+1:i+2]+name[i:i+1]+name[i+2:])
				}
			}
		typos:
			for _, typo := range typos {
				for _, sibling := range parent.Commands {
					if sibling != command && editDistance(sibling.Name, strings.ToLower(typo)) <= 1 {
						continue typos
					}
				}
				want := fmt.Sprintf("The closest command is '%s'.", name)
				if got := cli.SuggestCommand(parent.Commands, typo); got != want {
					t.Errorf("%s: SuggestCommand(%q) = %q, want %q", parent.Name, typo, got, want)
				}
			}
			visit(command)
		}
	}
	visit(commands.Command)
}

func TestSuggestCommandThresholdBoundary(t *testing.T) {
	for _, tc := range []struct {
		name, command, input, want string
	}{
		{"previous cutoff", "pause", "status", ""},
		{"below 0.85", "list", "list-integrations", ""},
		// Three matching letters and one common initial letter give exactly 0.85, which rounds slightly upward.
		{"at 0.85", "list", "lsti", ""},
		{"above 0.85", "list", "list-operations", "The closest command is 'list'."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := cli.SuggestCommand([]*cli.Command{{Name: tc.command}}, tc.input)
			if got != tc.want {
				t.Errorf("SuggestCommand(%q, %q) = %q, want %q", tc.command, tc.input, got, tc.want)
			}
		})
	}
}
