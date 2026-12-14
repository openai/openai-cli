package explore

import (
	"bytes"
	"io"
	"testing"

	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestWorkflowRequiresVisibleOperationAndExample(t *testing.T) {
	org := &cli.Command{Name: "org"}
	includeExample := true
	root := &cli.Command{Name: "openai", Commands: []*cli.Command{org}}
	count := func() int {
		n := 0
		catalog := commandsuggest.Catalog(root, "openai", nil, commandsuggest.CatalogHelp{},
			func(c *cli.Command) []*cli.Command { return c.Commands },
			func(c *cli.Command, _ string) []commandsuggest.Candidate {
				if c != org || !includeExample {
					return nil
				}
				return []commandsuggest.Candidate{commandsuggest.Example("openai", "org audit --unused-before 2026-09-01", "Audit keys")}
			})
		labelWorkflows(root, catalog, "openai")
		for _, candidate := range catalog {
			if candidate.Workflow != nil {
				n++
			}
		}
		return n
	}
	require.Zero(t, count())
	audit := &cli.Command{Name: "audit", Hidden: true}
	org.Commands = []*cli.Command{audit}
	require.Zero(t, count())
	audit.Hidden = false
	require.Equal(t, 1, count())
	audit.Metadata = map[string]any{"help-command-section": "Retired commands"}
	require.Zero(t, count())
	audit.Metadata, includeExample = nil, false
	require.Zero(t, count())
}

func TestWriteWorkflow(t *testing.T) {
	c := commandsuggest.Candidate{Command: "openai org members invite alice@example.com --dry-run",
		Workflow: &commandsuggest.Workflow{Title: "Invite a teammate", Requires: "Offline preview", Detail: "Preview an invitation."}}
	var out bytes.Buffer
	require.NoError(t, writeWorkflow(nil, &out, c))
	require.Equal(t, "\nInvite a teammate · Offline preview\nPreview an invitation.\n"+c.Command+"\n", out.String())
	require.ErrorIs(t, writeWorkflow(nil, failedSearchOutput{io.ErrClosedPipe}, c), io.ErrClosedPipe)
	require.ErrorIs(t, writeWorkflow(nil, failedSearchOutput{}, c), io.ErrShortWrite)
}
