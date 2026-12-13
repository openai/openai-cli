package vectorstores

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/openai/openai-go/v4"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var storeIDPattern = regexp.MustCompile(`^vs_[a-zA-Z0-9_-]+$`)

func validStoreID(id string) bool { return storeIDPattern.MatchString(id) }

// NameFlag keeps --name available for the new name on update.
func NameFlag(rename bool) *cli.StringFlag {
	f := &cli.StringFlag{Name: "store-name", Usage: "Select a store by its exact, unique name instead of its ID", OnlyOnce: true}
	if !rename {
		f.Aliases = []string{"name"}
	}
	return f
}

// MatchesName excludes non-string values that the SDK can coerce to strings.
func MatchesName(store openai.VectorStore, name string) bool {
	return store.Name == name && strings.HasPrefix(store.JSON.Name.Raw(), `"`)
}

// SDK fields can only represent one value. Inspect the original keys before
// trusting a page or store to select a target for a write.
func uniqueLookupFields(raw string, names ...string) bool {
	seen := make(map[string]bool)
	unique := true
	gjson.Parse(raw).ForEach(func(key, _ gjson.Result) bool {
		if slices.Contains(names, key.Str) {
			unique = !seen[key.Str]
			seen[key.Str] = true
		}
		return unique
	})
	return unique
}

// ResolveName checks every page, even after a match. A later page can
// contain a second store with the same name. Never select the first one.
func ResolveName(ctx context.Context, service Service, name string) (string, error) {
	if strings.TrimSpace(name) == "" {
		return "", workspaceFailure("Enter a nonempty store name.", nil)
	}
	var id, after string
	cursors := make(map[string]bool)
	matched := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		page, err := service.ListStores(ctx, after)
		if err != nil {
			return "", err
		}
		if page.ambiguousLookup {
			return "", workspaceFailure("The API returned an ambiguous store list. Use a store ID instead.", nil)
		}
		for _, store := range page.Stores {
			raw := store.JSON.Name.Raw()
			if !uniqueLookupFields(store.RawJSON(), "id", "name") || !validStoreID(store.ID) || (raw != "null" && !strings.HasPrefix(raw, `"`)) {
				return "", workspaceFailure("The API returned incomplete store details. Use a store ID instead.", nil)
			}
			matches := MatchesName(store, name)
			if previous, seen := matched[store.ID]; seen && previous != matches {
				return "", workspaceFailure("The store name changed during lookup. Check vector-stores list before retrying.", nil)
			}
			matched[store.ID] = matches
			if !matches {
				continue
			}
			if id != "" && id != store.ID {
				return "", workspaceFailure("Multiple vector stores have this name. Run openai vector-stores list and use the store ID.", nil)
			}
			id = store.ID
		}
		after = page.Next
		if after == "" {
			break
		}
		if cursors[after] {
			return "", workspaceFailure("The store list repeated a page. Use the store ID instead.", nil)
		}
		cursors[after] = true
	}
	if id == "" {
		return "", workspaceFailure("No vector store matches that exact name. Check the spelling and project with openai vector-stores list.", nil)
	}
	return id, nil
}

func getNamedStore(ctx context.Context, service Service, name string) (*openai.VectorStore, error) {
	id, err := ResolveName(ctx, service, name)
	if err != nil {
		return nil, err
	}
	store, err := service.GetStore(ctx, id)
	if err != nil {
		return nil, err
	}
	if !uniqueLookupFields(store.RawJSON(), "id", "name") || !MatchesName(*store, name) {
		return nil, workspaceFailure("The store name changed during lookup. Check vector-stores list before retrying.", nil)
	}
	return store, nil
}
