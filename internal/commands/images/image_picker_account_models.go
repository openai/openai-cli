package images

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/imagemodels"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v3"
	"github.com/urfave/cli/v3"
)

type imageAccountModelsMsg struct {
	ids []string
	err error
}

// Resolve root options before the asynchronous lookup. Draft flags belong to
// an Images POST and must never leak into the public model-list GET.
func prepareStudioModelLookup(ctx context.Context, root *cli.Command, opts SavingOptions) tea.Cmd {
	options, err := opts.RequestOptions(root, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, requestconfig.EmptyBody, true)
	if err != nil {
		return func() tea.Msg { return imageAccountModelsMsg{err: err} }
	}
	client := openai.NewClient(opts.DefaultRequestOptions(root)...)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		models, err := imagemodels.Account(ctx, &client.Models, options...)
		ids := make([]string, 0, len(models))
		for _, m := range models {
			if m.Status == imagemodels.StatusVisible {
				ids = append(ids, m.ID)
			}
		}
		return imageAccountModelsMsg{ids: ids, err: err}
	}
}
