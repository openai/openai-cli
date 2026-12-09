package explore

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestGuideResolvesOnlyInstalledActions(t *testing.T) {
	action := func(context.Context, *cli.Command) error { t.Fatal("lookup ran a command"); return nil }
	inputs := []cli.Flag{&cli.StringFlag{Name: "title"}}
	child := &cli.Command{Name: "create", Aliases: []string{"new"}, Flags: inputs, Action: action}
	root := &cli.Command{Name: "openai", Commands: []*cli.Command{
		{Name: "future", Commands: []*cli.Command{child}},
		{Name: "hidden", Hidden: true, Flags: inputs, Action: action},
		{Name: "retired", Flags: inputs, Action: action, Metadata: map[string]any{"help-command-section": "Retired commands"}},
		{Name: "passthrough", Flags: inputs, Action: action, SkipFlagParsing: true},
		{Name: "complex", ArgsUsage: "A B", Flags: inputs, Action: action},
		{Name: "empty", Action: action},
	}}
	Register(root)
	got, path := guideTarget(root, []string{"future", "new"})
	require.Same(t, child, got)
	require.Equal(t, []string{"future", "create"}, path)
	for _, words := range [][]string{nil, {"future"}, {"hidden"}, {"retired"}, {"passthrough"}, {"complex"}, {"empty"}, {"explore"}, {"future", "create", "--title"}} {
		c, _ := guideTarget(root, words)
		require.Nil(t, c)
	}
}

func TestGuideRequiredOperandFollowsFlags(t *testing.T) {
	command := &cli.Command{Name: "future", ArgsUsage: "PROMPT", Flags: []cli.Flag{&cli.StringFlag{Name: "model"}}}
	fields := guideFields(&cli.Command{}, command)
	m := testGuide(fields...)
	m.review()
	require.Contains(t, m.notice, "PROMPT")
	m.fields[0].input.Insert("-leading dash")
	m.fields[1].input.Insert("example")
	m.review()
	require.Equal(t, []string{"future", "create", "--model", "example", "--", "-leading dash"}, m.argv)
}

func TestGuideRefusesNoninteractiveInput(t *testing.T) {
	t.Setenv("TERM", "dumb")
	for _, args := range [][]string{{}, {"future"}, {"--shell-integration", "future"}, {"--suggestions", "future"}} {
		var out bytes.Buffer
		root := &cli.Command{Name: "openai", Reader: unreadSearchInput{}, Writer: &out, ErrWriter: &out, ExitErrHandler: func(context.Context, *cli.Command, error) {}}
		Register(root)
		err := root.Run(t.Context(), append([]string{"openai", "explore", "--guide"}, args...))
		var result cli.ExitCoder
		require.ErrorAs(t, err, &result)
		require.Equal(t, 2, result.ExitCode())
		require.Empty(t, out.String())
	}
}

func TestGuidePreservesRequestSelectionAndRefusesPrivateOverrides(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "synthetic-env")
	for _, tc := range []struct {
		arg     string
		allowed bool
	}{
		{"--project=demo", true}, {"--format=text", true}, {"--api-key=override", false},
		{"--header=synthetic", false}, {"--base-url=https://example.invalid/?query=private", false},
		{"--debug", false},
	} {
		root := &cli.Command{Name: "openai", Flags: []cli.Flag{
			&cli.StringFlag{Name: "project"}, &cli.StringFlag{Name: "format"}, &cli.StringFlag{Name: "api-key"},
			&cli.StringFlag{Name: "header"}, &cli.StringFlag{Name: "base-url"}, &cli.BoolFlag{Name: "debug"},
		}, Action: func(_ context.Context, root *cli.Command) error {
			args, ok := guideOptions(root)
			require.Equal(t, tc.allowed, ok, tc.arg)
			if ok {
				require.Equal(t, []string{tc.arg}, args)
			} else {
				require.Empty(t, args)
			}
			return nil
		}}
		require.NoError(t, root.Run(t.Context(), []string{"openai", tc.arg}))
	}
}
