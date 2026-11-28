package app

import (
	"io"
	"os"

	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	transformers "github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
)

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
