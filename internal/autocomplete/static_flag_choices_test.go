package autocomplete

import (
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestStaticFlagChoicesRespectFlagIdentityAndCuratedOverrides(t *testing.T) {
	spec := requestflag.CompletionSpec{Domain: requestflag.CompletionClosed, Values: []string{`"alpha"`, `"beta"`}}
	curated := &requestflag.Flag[string]{Name: "mode", Completion: spec}
	suppressed := &requestflag.Flag[string]{Name: "mode", Completion: spec}
	generated := &requestflag.Flag[string]{Name: "mode", Completion: spec}
	root := &cli.Command{Metadata: map[string]any{"completion-flag-values": map[cli.Flag][]ShellCompletion{
		curated:    {{Name: "custom", Usage: "Available here"}},
		suppressed: nil,
	}}}
	choices := StaticFlagChoices(root, curated)
	require.Equal(t, []string{"custom"}, choices)
	choices[0] = "edited"
	require.Equal(t, []string{"custom"}, StaticFlagChoices(root, curated))
	require.Empty(t, StaticFlagChoices(root, suppressed))
	require.Equal(t, []string{"alpha", "beta"}, StaticFlagChoices(root, generated))
	require.Empty(t, StaticFlagChoices(root, &cli.StringFlag{Name: "mode", Value: "private default"}))
}
