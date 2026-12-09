package explore

import (
	"testing"

	"github.com/openai/openai-cli/internal/autocomplete"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestGuideFieldsDiscoverNewFlagsWithoutParsing(t *testing.T) {
	root := &cli.Command{Name: "openai", Flags: []cli.Flag{&cli.StringFlag{Name: "global"}}}
	id := &requestflag.Flag[string]{Name: "thing-id", Required: true, PathParam: "thing_id", Usage: "Thing identifier."}
	require.False(t, id.IsRequired(), "the parser also accepts this field from stdin")
	command := &cli.Command{Name: "future", Flags: []cli.Flag{
		&cli.BoolFlag{Name: "enabled"},
		id,
		&requestflag.Flag[[]string]{Name: "tags", BodyPath: "tags"},
		&cli.StringFlag{Name: "title", Required: true, Usage: "Give it a title.", Value: "private default"},
		&requestflag.Flag[string]{Name: "mode", Completion: requestflag.CompletionSpec{
			Domain: requestflag.CompletionClosed, Values: []string{`"alpha"`, `"beta"`},
		}},
	}}
	root.Commands = []*cli.Command{command}
	want := []guideField{
		{name: "thing-id", required: true, help: "Thing identifier."},
		{name: "title", required: true, help: "Give it a title."},
		{name: "enabled", boolean: true, choices: []string{"true", "false"}},
		{name: "tags", repeatable: true},
		{name: "mode", choices: []string{"alpha", "beta"}},
	}
	require.True(t, guideHasFields(command))
	require.Equal(t, want, guideFields(root, command))
	require.Equal(t, want, guideFields(root, command))
	for _, flag := range command.Flags {
		require.False(t, flag.IsSet())
	}
}

func TestGuideFieldsOmitHiddenConstantsAndCredentials(t *testing.T) {
	command := &cli.Command{Flags: []cli.Flag{
		&cli.StringFlag{Name: "hidden", Hidden: true},
		&cli.BoolFlag{Name: "help"},
		&requestflag.Flag[string]{Name: "fixed", Const: true, Required: true},
		&cli.StringFlag{Name: "api-key"},
		&requestflag.Flag[string]{Name: "custom-auth", HeaderPath: "X-API-Key"},
		&cli.StringFlag{Name: "auth", Aliases: []string{"admin-api-key"}},
		&cli.StringFlag{Name: "profile"},
		&cli.StringFlag{Name: "invalid\x1b"},
	}}
	require.False(t, guideHasFields(command))
	require.Empty(t, guideFields(&cli.Command{}, command))
}

func TestGuideFieldsUseOnlySafeStaticText(t *testing.T) {
	flag := &cli.StringFlag{Name: "mode", Usage: "Choose\x1b[31m mode.\nDetails."}
	root := &cli.Command{Metadata: map[string]any{"completion-flag-values": map[cli.Flag][]autocomplete.ShellCompletion{
		flag: {{Name: "safe"}, {Name: "invalid\ninput"}, {Name: "invalid\x1b[31m"}, {Name: ""}},
	}}}
	fields := guideFields(root, &cli.Command{Flags: []cli.Flag{flag}})
	require.Len(t, fields, 1)
	require.Contains(t, fields[0].help, "Choose")
	require.NotContains(t, fields[0].help, "\x1b")
	require.NotContains(t, fields[0].help, "Details")
	require.Equal(t, []string{"safe"}, fields[0].choices)
}

func GuideFieldsForTest(root, command *cli.Command) (names, required []string, choices map[string][]string) {
	if !canGuide(command) {
		return nil, nil, nil
	}
	choices = make(map[string][]string)
	for _, f := range guideFields(root, command) {
		names = append(names, f.name)
		if f.required {
			required = append(required, f.name)
		}
		choices[f.name] = f.choices
	}
	return
}

// Exercise route selection and review against the assembled command tree without executing it.
func GuidePreviewForTest(root *cli.Command, words []string, values map[string]string) (string, string) {
	target, path := guideTarget(root, words)
	if target == nil {
		return "", "unsupported route"
	}
	m := newGuide(guideFields(root, target), path, nil, "openai", "bash")
	for i, field := range m.fields {
		m.fields[i].input.Insert(values[field.name])
	}
	m.review()
	return m.preview, m.notice
}
