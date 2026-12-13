package app

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// The SDK auto-pager can report EOF for a missing data array. Read the
// original envelope so JSONL consumers can distinguish that from zero matches.
type storedCompletionRecords struct {
	ctx               context.Context
	client            openai.Client
	options           []option.RequestOption
	items             []gjson.Result
	current           output.JSON
	after             string
	done              bool
	err               error
	interruptRequests bool

	// Brent's cycle detector retains one checkpoint, independent of page count.
	checkpoint      string
	distance, power uint64
}

func newStoredCompletionRecords(ctx context.Context, cmd *cli.Command) (*storedCompletionRecords, error) {
	options, err := FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets, EmptyBody, false)
	if err != nil {
		return nil, err
	}
	return &storedCompletionRecords{
		ctx: ctx, client: openai.NewClient(GetDefaultRequestOptions(cmd)...), options: options,
		checkpoint: cmd.String("after"), power: 1,
	}, nil
}

func (r *storedCompletionRecords) Current() output.JSON { return r.current }
func (r *storedCompletionRecords) Err() error           { return r.err }

func (r *storedCompletionRecords) Next() bool {
	if r.err != nil {
		return false
	}
	if len(r.items) == 0 && !r.done {
		r.current = output.JSON{}
		r.items = nil
		r.err = r.readPage()
	}
	if r.err != nil || len(r.items) == 0 {
		return false
	}
	r.current = output.JSON{Result: r.items[0]}
	r.items = r.items[1:]
	return true
}

func (r *storedCompletionRecords) readPage() error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	var raw []byte
	options := append(r.options[:len(r.options):len(r.options)], option.WithResponseBodyInto(&raw))
	if r.after != "" {
		options = append(options, option.WithQuery("after", r.after))
	}
	request := func(ctx context.Context) error {
		_, err := r.client.Chat.Completions.List(ctx, openai.ChatCompletionListParams{}, options...)
		return err
	}
	// Stdout has no temporary file. Keep normal interrupt handling while
	// writing to a potentially blocked pipe, and cancel HTTP requests directly.
	var err error
	if r.interruptRequests {
		err = withExportSignals(r.ctx, request)
	} else {
		err = request(r.ctx)
	}
	if err != nil {
		return err
	}
	items, more, err := parseStoredCompletionPage(r.ctx, raw)
	if err != nil {
		return err
	}
	if more {
		cursor := items[len(items)-1].Get("id").Str
		if cursor == r.after || cursor == r.checkpoint {
			return &listview.PaginationError{}
		}
		// Clone substrings so a cursor never pins a previous response.
		r.after = strings.Clone(cursor)
		r.distance++
		if r.distance == r.power {
			r.checkpoint, r.distance = r.after, 0
			r.power *= 2
		}
	}
	r.items, r.done = items, !more
	return r.ctx.Err()
}

var errStoredCompletionPage = &commands.LocalError{
	Message: "The API returned an invalid stored Chat Completion page. Output may be incomplete. Check the response source and retry.",
}

func parseStoredCompletionPage(ctx context.Context, raw []byte) ([]gjson.Result, bool, error) {
	if !utf8.Valid(raw) || !json.Valid(raw) {
		return nil, false, errStoredCompletionPage
	}
	// A duplicate pagination field can conceal later records. Keep the item
	// bytes intact, including unknown fields and arbitrary-precision numbers.
	page := gjson.ParseBytes(raw)
	var data, more, last gjson.Result
	valid := page.IsObject()
	page.ForEach(func(key, value gjson.Result) bool {
		switch key.Str {
		case "data":
			valid = !data.Exists() && value.IsArray()
			data = value
		case "has_more":
			valid = !more.Exists() && (value.Type == gjson.True || value.Type == gjson.False)
			more = value
		case "last_id":
			valid = !last.Exists() && (value.Type == gjson.String || value.Type == gjson.Null)
			last = value
		case "object":
			valid = value.Str == "list"
		case "error":
			valid = value.Type == gjson.Null
		}
		return valid
	})
	if !valid || !data.Exists() || !more.Exists() {
		return nil, false, errStoredCompletionPage
	}
	items := data.Array()
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		id := item.Get("id")
		if !item.IsObject() || id.Type != gjson.String || strings.TrimSpace(id.Str) == "" {
			return nil, false, errStoredCompletionPage
		}
	}
	if more.Bool() && len(items) == 0 {
		return nil, false, &listview.PaginationError{}
	}
	if last.Str != "" && (len(items) == 0 || last.Str != items[len(items)-1].Get("id").Str) {
		return nil, false, errStoredCompletionPage
	}
	return items, more.Bool(), nil
}

func withExportSignals(parent context.Context, run func(context.Context) error) error {
	ctx, stop := output.DownloadSignalContext(parent)
	err := run(ctx)
	stop()
	// stop cancels the child even on success. Preserve only an actual signal.
	var signal *output.DownloadSignalError
	if errors.As(context.Cause(ctx), &signal) {
		return errors.Join(err, signal)
	}
	return errors.Join(err, parent.Err())
}
