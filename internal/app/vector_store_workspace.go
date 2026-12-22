package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands/vectorstores"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func configureVectorStoreWorkspace(root *cli.Command) {
	vectorstores.Configure(root, vectorstores.Options{
		NewService: func(ctx context.Context, command *cli.Command) (vectorstores.Service, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			// Reserve terminal input for the workspace. Reuse ordinary request
			// configuration for credentials, headers, project, endpoint and mTLS.
			options, err := FlagOptions(command, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, true)
			if err != nil {
				return nil, err
			}
			client := openai.NewClient(append(GetDefaultRequestOptions(command), options...)...)
			// Confirmation covers the original store and batch writes only.
			// Inventory reads keep the client's normal retry and redirect policy.
			return vectorstores.NewService(client, request.ConfirmedMutationOptions(command, false)...), nil
		},
		WriteStore: func(ctx context.Context, cmd *cli.Command, store *openai.VectorStore) error {
			root := cmd.Root()
			opts := ShowJSONOpts{
				Context: ctx, Operation: "(resource) vector_stores > (method) create", Title: "vector-stores duplicate",
				OutputKind: OutputResponse, Format: root.String("format"), ExplicitFormat: root.IsSet("format"),
				RawOutput: root.Bool("raw-output"), Transform: root.String("transform"),
				Stdout: root.Writer, Stderr: root.ErrWriter,
			}
			if resolvedOutputFormat(opts) == "text" && opts.Transform == "" && !opts.RawOutput {
				_, err := fmt.Fprintf(root.Writer, "Created %s. Check indexing with openai vector-stores files list %s.\n", store.ID, store.ID)
				return err
			}
			return showPreparedJSON(gjson.Parse(store.RawJSON()), opts)
		},
		ErrorMessage: func(err error) string {
			var apierr *openai.Error
			if errors.As(err, &apierr) {
				return readableAPIErrorMessageTo(root, err, apierr, workspaceError)
			}
			return localErrorMessage(root, err)
		},
	})
}
