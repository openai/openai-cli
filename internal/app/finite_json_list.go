package app

import (
	"errors"
	"strings"

	"github.com/openai/openai-cli/internal/jsonview"
	clioutput "github.com/openai/openai-cli/internal/output"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-go/v4/packages/pagination"
)

// The SDK's single-response pagers also feed JSONL and projections. Check
// their raw items lazily so a bad result cannot erase a valid mutation receipt.
// Model selection requires the concrete pager and validates its page on read.
func needsItemValidation[T any](source jsonview.Iterator[T], opts ShowJSONOpts) bool {
	if opts.OutputKind != OutputPageItem || opts.Operation == "(resource) models > (method) list" {
		return false
	}
	if checked, ok := source.(*listPageIterator[T]); ok {
		source = checked.Iterator
	}
	_, single := source.(*pagination.PageAutoPager[T])
	return single
}

// Only finite-item boundaries produce arrays. Extraction and raw output retain
// their record contracts, even when their selected format is JSON.
func showFiniteJSONList(source jsonview.Iterator[any], maximum int64, opts ShowJSONOpts, selectTransformer transformerSelector, modelsList modelActions) (bool, error) {
	if opts.OutputKind != OutputPageItem || !strings.EqualFold(opts.Format, "json") || opts.Transform != "" || opts.RawOutput {
		return false, nil
	}
	if err := errors.Join(opts.Context.Err(), source.Err()); err != nil {
		return true, err
	}
	if maximum != 0 {
		if handled, err := modelsList.selectItems(); handled {
			return true, err
		}
	}
	return true, clioutput.WriteFiniteJSONList(source, clioutput.FiniteJSONListOptions{
		IteratorOptions: clioutput.IteratorOptions{
			Context:   opts.Context,
			Transform: selectOutputTransformer(opts, selectTransformer),
			Route:     transformers.Route{Operation: opts.Operation, OutputKind: opts.OutputKind},
			Limit:     maximum,
		},
		Stdout:   opts.Stdout,
		Terminal: isTerminal(opts.Stdout),
		Title:    opts.Title,
	})
}
