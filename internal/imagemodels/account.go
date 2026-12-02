package imagemodels

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// Account returns image-family IDs from the public model list. Model metadata
// does not describe capabilities of opaque IDs or prove permission to generate.
func Account(ctx context.Context, service *openai.ModelService, opts ...option.RequestOption) ([]Result, error) {
	page, err := service.List(ctx, append(slices.Clone(opts), option.WithMaxRetries(0))...)
	if err != nil {
		return nil, err
	}
	if page == nil || !page.JSON.Data.Valid() {
		return nil, errors.New("API model list has no data array")
	}
	catalog := map[string]Entry{}
	for _, e := range Catalog(true) {
		catalog[e.ID] = e
	}
	seen := map[string]bool{}
	now := time.Now()
	results := make([]Result, 0)
	for i := range page.Data {
		model := &page.Data[i]
		id := model.ID
		entry, known := catalog[id]
		if !known {
			if !strings.HasPrefix(id, "gpt-image-") && !strings.HasPrefix(id, "chatgpt-image-") {
				continue
			}
			if strings.IndexFunc(id, func(r rune) bool {
				return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-._", r))
			}) >= 0 {
				continue
			}
			entry = Entry{ID: id}
		}
		if !seen[id] {
			seen[id] = true
			results = append(results, classify(entry, model, nil, now))
		}
	}
	slices.SortFunc(results, func(a, b Result) int { return strings.Compare(a.ID, b.ID) })
	return results, nil
}
