package app

import (
	"context"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/vectorstores"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/urfave/cli/v3"
)

const storeLookupKey = "resolve-vector-store-name"

// Register on the original resource nodes before the nested routes are cloned.
func configureVectorStoreNames(root *cli.Command) {
	for _, resource := range root.Commands {
		switch resource.Name {
		case "vector-stores", "vector-stores:files", "vector-stores:file-batches":
		default:
			continue
		}
		for _, cmd := range resource.Commands {
			if resource.Name == "vector-stores" && cmd.Name == "list" {
				cmd.Flags = append(cmd.Flags, &cli.StringFlag{Name: "name", Aliases: []string{"store-name"}, OnlyOnce: true, Usage: "Show all stores with this exact name"})
				cmd.Action = filterStoreList(cmd.Action)
				continue
			}
			if !slices.ContainsFunc(cmd.Flags, func(f cli.Flag) bool { return slices.Contains(f.Names(), "vector-store-id") }) {
				continue
			}
			update := resource.Name == "vector-stores" && cmd.Name == "update"
			selector := vectorstores.NameFlag(update)
			for _, flag := range cmd.Flags {
				if name, ok := flag.(*requestflag.Flag[*string]); update && ok && name.Name == "name" {
					name.Usage = "New name for the selected store"
				}
				if path, ok := flag.(interface{ GetPathParam() string }); ok && path.GetPathParam() != "" && path.GetPathParam() != "vector_store_id" {
					selector.Usage = "Select by exact, unique store name and pass --" + flag.Names()[0] + " explicitly"
				}
			}
			cmd.Flags = append(cmd.Flags, selector)
			if cmd.Metadata == nil {
				cmd.Metadata = make(map[string]any)
			}
			cmd.Metadata[storeLookupKey] = true
			cmd.Metadata["help-path-alternative"] = map[string]string{"vector-store-id": "store-name"}
		}
	}
}

// Only the lookup uses this client. Do not forward the target's body, filters,
// list-pager callbacks, or destructive confirmation to the store inventory.
func resolveVectorStore(ctx context.Context, cmd *cli.Command, headers []option.RequestOption) error {
	if cmd.Args().Present() && localcommands.ResourceName(cmd) != "vector-stores" {
		return &localcommands.LocalError{Message: "With a store name, pass the file or batch ID using --file-id or --batch-id."}
	}
	if cmd.IsSet("vector-store-id") {
		return &localcommands.LocalError{Message: "Choose either a vector store ID or a store name."}
	}
	opts := requestconfig.DefaultOptions(cmd, Version)
	service := vectorstores.NewService(openai.NewClient(append(opts, headers...)...))
	id, err := vectorstores.ResolveName(ctx, service, cmd.String("store-name"))
	if err != nil {
		return err
	}
	return cmd.Set("vector-store-id", id)
}

type namedStores struct {
	PreparedListIterator[openai.VectorStore]
	name string
}

func (i *namedStores) Next() bool {
	for i.PreparedListIterator.Next() {
		if vectorstores.MatchesName(i.Current(), i.name) {
			return true
		}
	}
	return false
}

func filterStoreList(original cli.ActionFunc) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.IsSet("name") {
			return original(ctx, cmd)
		}
		if cmd.Args().Present() {
			return &localcommands.LocalError{Message: "Use vector-stores list --name NAME without positional arguments."}
		}
		if strings.TrimSpace(cmd.String("name")) == "" {
			return &localcommands.LocalError{Message: "Enter a nonempty store name."}
		}
		root := cmd.Root()
		if root.String("format") == "raw" {
			return &localcommands.LocalError{Message: "Use --format json with --name. Raw output preserves the unfiltered API page."}
		}
		options, err := FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, false)
		if err != nil {
			return err
		}
		client := openai.NewClient(GetDefaultRequestOptions(cmd)...)
		iter := PrepareListIterator[openai.VectorStore](ctx, func(ctx context.Context) *pagination.CursorPageAutoPager[openai.VectorStore] {
			return client.VectorStores.ListAutoPaging(ctx, openai.VectorStoreListParams{}, options...)
		})
		limit := int64(-1)
		if cmd.IsSet("max-items") {
			limit = cmd.Int64("max-items")
		}
		return ShowJSONIterator(&namedStores{iter, cmd.String("name")}, limit, ShowJSONOpts{
			Context: ctx, Operation: "(resource) vector_stores > (method) list", OutputKind: OutputPageItem,
			ExplicitFormat: root.IsSet("format"), Format: root.String("format"), RawOutput: root.Bool("raw-output"),
			Title: "vector-stores list", Transform: root.String("transform"),
		})
	}
}
