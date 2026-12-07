package app

import (
	"context"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"unicode"

	localcommands "github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/skills"
	"github.com/openai/openai-cli/internal/jsonview"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type responseAnswerOnlyKey struct{}

type responseAnswerOptions struct {
	requireVisibleText bool
}

func configureResponseAnswerOutput(root *cli.Command) {
	resource := root.Command("responses")
	if resource == nil {
		return
	}
	create := resource.Command("create")
	if create == nil || create.Action == nil {
		return
	}
	create.Flags = append(create.Flags, &cli.BoolFlag{
		Name:  "answer-only",
		Usage: "Write only the answer text to stdout, including when streaming. Use > to save it.",
	})
	next := create.Action
	create.Action = func(ctx context.Context, cmd *cli.Command) error {
		if !cmd.Bool("answer-only") {
			return next(ctx, cmd)
		}
		root := cmd.Root()
		switch {
		case root.IsSet("format") && root.String("format") != "auto":
			return &localcommands.LocalError{Message: "--answer-only requires --format auto or no --format option."}
		case root.String("transform") != "", root.Bool("raw-output"), cmd.IsSet("max-items"):
			return &localcommands.LocalError{Message: "--answer-only cannot be combined with --transform, --raw-output, or --max-items."}
		}
		opts := responseAnswerOptions{requireVisibleText: skills.FromPicker(cmd)}
		return next(context.WithValue(ctx, responseAnswerOnlyKey{}, opts), cmd)
	}
}

func responseAnswerOnly(ctx context.Context) bool {
	_, enabled := ctx.Value(responseAnswerOnlyKey{}).(responseAnswerOptions)
	return enabled
}

func showOnlyResponseAnswer(value gjson.Result, opts ShowJSONOpts) error {
	switch value.Get("status").Str {
	case "completed":
		if value.Get("error").Type != gjson.Null || value.Get("incomplete_details").Type != gjson.Null {
			return &localcommands.LocalError{Message: "The response contains an error or incomplete result."}
		}
	case "failed":
		return &localcommands.LocalError{Message: "The response failed."}
	case "incomplete":
		return &localcommands.LocalError{Message: "The response is incomplete."}
	default:
		return &localcommands.LocalError{Message: "The response has not completed. Use the default output to see its status."}
	}
	parts, err := transformers.ProjectResponseOutputText(opts.Context, value)
	if err != nil {
		return err
	}
	// A blank answer would leave only the picker's selection receipt. Preserve
	// whitespace in scripted output and let refusals keep their own diagnostic.
	options, _ := opts.Context.Value(responseAnswerOnlyKey{}).(responseAnswerOptions)
	if options.requireVisibleText && !slices.ContainsFunc(parts, func(p readable.StreamPart) bool {
		return p.Refusal || strings.IndexFunc(p.Text, func(r rune) bool {
			return !unicode.IsSpace(r) && !unicode.In(r, unicode.Cf, unicode.Variation_Selector)
		}) >= 0
	}) {
		parts = nil
	}
	writer := readable.NewAnswerStreamWriter(clioutput.Writer{Context: opts.Context, Sink: opts.Stdout})
	if err := writeResponseAnswerParts(writer, parts); err != nil {
		return err
	}
	return finishResponseAnswer(writer)
}

func showOnlyResponseAnswerStream(iter jsonview.Iterator[clioutput.JSON], opts ShowJSONOpts) error {
	writer := readable.NewAnswerStreamWriter(clioutput.Writer{Context: opts.Context, Sink: opts.Stdout})
	route := transformers.Route{Operation: opts.Operation, OutputKind: opts.OutputKind}
	var answer transformers.ResponseAnswerStream
	for iter.Next() {
		if err := iter.Err(); err != nil {
			return errors.Join(err, writer.Finish())
		}
		parts := answer.Project(iter.Current().Result, route)
		if err := writeResponseAnswerParts(writer, parts); err != nil {
			return errors.Join(err, writer.Finish())
		}
	}
	if err := iter.Err(); err != nil {
		return errors.Join(err, writer.Finish())
	}
	return finishResponseAnswer(writer)
}

func writeResponseAnswerParts(writer *readable.StreamWriter, parts []readable.StreamPart) error {
	for _, part := range parts {
		if part.Refusal {
			return &localcommands.LocalError{Message: "The response contains a refusal. Use JSON output to inspect the full response."}
		}
	}
	err := writer.Write(readable.StreamEvent{Parts: parts})
	switch {
	case errors.Is(err, readable.ErrAnswerTextRevised):
		return &localcommands.LocalError{Message: "The stream revised text already written to stdout. Output may be incomplete."}
	case errors.Is(err, readable.ErrAnswerTextInterleaved):
		return &localcommands.LocalError{Message: "The stream interleaved answer text. Output may be incomplete."}
	}
	return err
}

func finishResponseAnswer(writer *readable.StreamWriter) error {
	if !writer.HasOutput() {
		return &localcommands.LocalError{Message: "The response did not contain answer text. Use JSON output to inspect the full response."}
	}
	return writer.Finish()
}

func showResponseAnswer(value gjson.Result, opts ShowJSONOpts) (bool, error) {
	format := opts.Format
	if format == "" {
		format = "auto"
	}
	if !terminal.AutomaticPresentation(format, isTerminal(opts.Stdout), os.Getenv) {
		return false, nil
	}
	answer, err := transformers.ProjectResponseAnswer(opts.Context, value, transformers.Route{
		Operation: opts.Operation, OutputKind: opts.OutputKind,
	})
	if err != nil || answer.Text == "" {
		return err != nil, err
	}
	out := clioutput.Writer{Context: opts.Context, Sink: opts.Stdout}
	if err := readable.WriteText(out, answer.Text); err != nil {
		return true, err
	}
	style := listview.NewFieldStyle(resourceColorProfile(opts), os.Getenv("COLORFGBG"))
	if _, err := io.WriteString(out, "\n"+style.Label("Model:")+" "+readable.InlineText(answer.Model)+
		"\n"+style.Label("Response ID:")+" "+readable.InlineText(answer.ID)+"\n"); err != nil {
		return true, err
	}
	if answer.Details.Exists() {
		if _, err := io.WriteString(out, "\n"+style.Label("Details")+"\n"); err != nil {
			return true, err
		}
		if err := readable.Write(out, answer.Details); err != nil {
			return true, err
		}
	}
	recordDefaultAPIResponse(opts)
	return true, writeOutputHint(opts, clioutput.ResourceSummaryHint)
}
