package clihelp

import (
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

func TestSynopsisShowsRequiredInputsAndStdinKeys(t *testing.T) {
	command := &cli.Command{Name: "create", Flags: []cli.Flag{
		&requestflag.Flag[string]{Name: "file", Required: true, FileInput: true, BodyPath: "file"},
		&requestflag.Flag[string]{Name: "file-purpose", Required: true, BodyPath: "purpose"},
		&cli.StringFlag{Name: "required-cli", Required: true},
		&cli.IntFlag{Name: "limit"},
		&cli.BoolFlag{Name: "hidden", Hidden: true},
	}}
	got := commandSynopsis(command, "openai files create", "openai", 64)
	for _, want := range []string{"[--file=PATH]", "[--file-purpose=TEXT]", "--required-cli=TEXT", "[--limit=INTEGER]"} {
		if !strings.Contains(got, want) {
			t.Errorf("synopsis lost %q: %s", want, got)
		}
	}
	if strings.Contains(got, "[--required-cli") || strings.Contains(got, "hidden") {
		t.Fatalf("required or hidden CLI input changed: %s", got)
	}
	note := synopsisInputNote(command)
	for _, want := range []string{"Required request inputs: --file, --file-purpose.", "flags or piped JSON/YAML", "JSON/YAML keys: file, purpose."} {
		if !strings.Contains(note, want) {
			t.Errorf("required input note lost %q: %s", want, note)
		}
	}
}

func TestSynopsisFoldsOnlyLongOptionalFlagLists(t *testing.T) {
	command := &cli.Command{
		Name:     "items",
		Commands: []*cli.Command{{Name: "list"}},
		Metadata: map[string]any{"help-positional-flags": []string{"model"}, "help-optional-command": true},
		Flags: []cli.Flag{
			&requestflag.Flag[string]{Name: "model", PathParam: "model", Required: true},
			&cli.StringFlag{Name: "first"},
			&cli.StringSliceFlag{Name: "tag", Required: true},
			&cli.StringFlag{Name: "second"},
			&requestflag.Flag[[]string]{Name: "message", BodyPath: "messages", Required: true},
			&cli.StringFlag{Name: "third"},
			&cli.StringFlag{Name: "fourth"},
			&cli.BoolFlag{Name: "hidden", Hidden: true},
		},
	}
	invocation := "'/tmp/CLI build/openai'"
	synopsis := func(width int) string {
		text := commandSynopsis(command, invocation+" items", invocation, width)
		return strings.Join(strings.Fields(text), " ")
	}
	small := synopsis(40)
	for _, want := range []string{"[--first=TEXT]", "[--second=TEXT]", "[--third=TEXT]", "[--fourth=TEXT]"} {
		if !strings.Contains(small, want) {
			t.Fatalf("small synopsis lost %q: %s", want, small)
		}
	}
	command.Flags = append(command.Flags, &cli.StringFlag{Name: "fifth"})
	want := invocation + " items [COMMAND] [MODEL | --model=MODEL] --tag=TEXT... [--message=TEXT]... [FLAGS]"
	for _, width := range []int{40, 120} {
		if got := synopsis(width); got != want {
			t.Fatalf("width %d: got %q, want %q", width, got, want)
		}
	}
	help := commandHelpAtWidth(command, invocation, "items", 120)
	for _, text := range []string{"flags or piped JSON/YAML", "JSON/YAML keys: model, messages.", "--first=TEXT", "--fifth=TEXT"} {
		if !strings.Contains(help, text) {
			t.Errorf("full help lost %q: %s", text, help)
		}
	}
}

func TestSynopsisUsesOnlyVerifiedPositionalAliases(t *testing.T) {
	model := &requestflag.Flag[string]{Name: "model", PathParam: "model", Required: true}
	other := &requestflag.Flag[string]{Name: "other", PathParam: "other_id", Required: true}
	command := &cli.Command{Name: "retrieve", Flags: []cli.Flag{model, other,
		&cli.StringFlag{Name: "format"},
		&requestflag.Flag[string]{Name: "hidden", PathParam: "hidden", Hidden: true},
	}, Metadata: map[string]any{"help-positional-flags": []string{"model", "format", "unknown", "hidden", "model"}}}
	got := commandSynopsis(command, "openai models retrieve", "openai", 100)
	if strings.Count(got, "[MODEL | --model=MODEL]") != 1 || !strings.Contains(got, "[--other=TEXT]") {
		t.Fatalf("positional metadata did not match visible path flags: %s", got)
	}
	for _, absent := range []string{"FORMAT |", "unknown", "hidden", "TEXT | --other"} {
		if strings.Contains(got, absent) {
			t.Fatalf("invented positional argument %q: %s", absent, got)
		}
	}
	if !strings.Contains(synopsisInputNote(command), "positional arguments can replace their matching flags") {
		t.Fatal("positional source was not explained")
	}
}

func TestSynopsisOmitsNestedFieldsOnlyWithVisibleParent(t *testing.T) {
	outer := &requestflag.Flag[map[string]any]{Name: "settings"}
	inner := &visibleSynopsisInnerFlag{InnerFlag: &requestflag.InnerFlag[string]{Name: "settings.mode", OuterFlag: outer}}
	command := &cli.Command{Name: "create", Flags: []cli.Flag{outer, inner}}
	got := commandSynopsis(command, "openai items create", "openai", 80)
	if !strings.Contains(got, "[--settings=JSON]") || strings.Contains(got, "settings.mode") {
		t.Fatalf("nested synopsis is redundant: %s", got)
	}
	help := commandHelpAtWidth(command, "openai", "items create", 80)
	if !strings.Contains(help, "--settings.mode=TEXT") {
		t.Fatalf("nested option disappeared from the full reference: %s", help)
	}
	outer.Hidden = true
	got = commandSynopsis(command, "openai items create", "openai", 80)
	if !strings.Contains(got, "[--settings.mode=TEXT]") {
		t.Fatalf("nested flag lacks a visible parent and was omitted: %s", got)
	}
}

type visibleSynopsisInnerFlag struct {
	*requestflag.InnerFlag[string]
}

func (*visibleSynopsisInnerFlag) IsVisible() bool { return true }

func TestSynopsisPreservesAuthoredUsageAndSafeInvocation(t *testing.T) {
	invocation := "'/tmp/CLI build/openai'"
	command := &cli.Command{UsageText: "openai images preview [--inline auto|on] FILE\nAn openai token inside prose stays unchanged."}
	got := commandSynopsis(command, invocation+" images preview", invocation, 40)
	want := "  " + invocation + " images preview\n    [--inline auto|on] FILE\n  An openai token inside prose stays unchanged.\n"
	if got != want {
		t.Fatalf("authored usage changed: %q", got)
	}
	command.UsageText = ""
	command.Flags = []cli.Flag{&cli.StringFlag{Name: "first"}, &cli.StringFlag{Name: "second"}}
	got = commandSynopsis(command, invocation+" items create", invocation, 40)
	if !strings.Contains(got, invocation) || !strings.Contains(got, "\n    [--first=TEXT]") || !strings.Contains(got, "[--second=TEXT]") {
		t.Fatalf("synopsis split the invocation or failed to wrap options: %s", got)
	}
}

func TestSynopsisWrapsAuthoredOptionsAsUnits(t *testing.T) {
	for _, tc := range []struct{ name, usage string }{
		{"openai images edit", "[--image=PATH | --reference=SOURCE]... [--prompt=TEXT] [FLAGS]"},
		{"openai admin org projects create", "NAME [--geography eu | --residency CONFIG] [--dry-run | --yes] [FLAGS]"},
		{"openai org members invite", "EMAIL --project NAME_OR_ID [--role ROLE] [--dry-run | --yes]"},
	} {
		command := &cli.Command{UsageText: tc.name + " " + tc.usage}
		for _, width := range []int{40, 79, 120} {
			got := commandSynopsis(command, tc.name, "openai", width)
			if strings.Join(strings.Fields(got), " ") != command.UsageText {
				t.Errorf("width %d changed command syntax: %q", width, got)
			}
			for _, line := range strings.Split(got, "\n") {
				if len(line) > width {
					t.Errorf("width %d exceeded by %q", width, line)
				}
			}
			if strings.Contains(tc.usage, "--dry-run") && !strings.Contains(got, "[--dry-run | --yes]") {
				t.Errorf("width %d split a short alternative: %q", width, got)
			}
		}
	}
}

func TestSynopsisWrapsLongAlternativesBetweenCompleteTokens(t *testing.T) {
	flag := &requestflag.Flag[string]{Name: "project-resource-identifier", PathParam: "project_resource_identifier", Required: true}
	command := &cli.Command{Flags: []cli.Flag{flag}, Metadata: map[string]any{"help-positional-flags": []string{flag.Name}}}
	command.Metadata["help-flag-labels"] = []FlagLabel{{Owner: command, Names: []string{flag.Name}, Label: "PROJECT_RESOURCE_IDENTIFIER"}}
	got := commandSynopsis(command, "openai collections retrieve", "openai", 79)
	for _, line := range strings.Split(got, "\n") {
		if len(line) > 79 {
			t.Fatalf("synopsis exceeds available width: %q", line)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(got), " "), "[PROJECT_RESOURCE_IDENTIFIER | --project-resource-identifier=PROJECT_RESOURCE_IDENTIFIER]") {
		t.Fatalf("synopsis changed positional alternatives: %s", got)
	}
}

func TestSynopsisNamesOnlyInstalledStructuredAlternatives(t *testing.T) {
	input := &requestflag.Flag[any]{Name: "query", Required: true, BodyPath: "query", InputPolicy: requestflag.InputPolicyTextStructured}
	command := &cli.Command{Name: "search", Flags: []cli.Flag{input}}
	requestflag.AddStructuredFlags(command)
	note := synopsisInputNote(command)
	if !strings.Contains(note, "--query or --query-structured") || !strings.HasSuffix(note, "JSON/YAML keys: query.") {
		t.Fatalf("expected two ways to supply one request field: %s", note)
	}
	command.Flags[1] = &cli.StringFlag{Name: "query-structured"}
	if note := synopsisInputNote(command); strings.Contains(note, "--query-structured") {
		t.Fatalf("unrelated flag described as a substitute: %s", note)
	}
}
