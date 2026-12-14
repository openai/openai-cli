package explore

import (
	"fmt"
	"io"

	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/urfave/cli/v3"
)

// The commands identify existing help examples or installed routes. Never build
// shell input from the workflow labels, query, or user configuration.
var workflows = []struct{ title, route, args, requires, detail string }{
	{"Report last month's spend", "org costs report", "--period last-month",
		"Admin key", "Show costs by project for the previous UTC calendar month."},
	{"Create a production project", "admin org projects create", "production --geography eu --dry-run",
		"Offline preview", "Preview an EU project without creating it."},
	{"Invite a teammate", "org members invite", "alice@example.com --project production --dry-run",
		"Offline preview", "Preview an invitation without sending it."},
	{"Audit stale keys", "org audit", "--unused-before 2026-09-01",
		"Admin key", "Replace the UTC cutoff. Review unused keys without deleting them."},
	{"Review project access", "org access explain", "--project production --user-id user_123 --format json",
		"Admin key", "Replace the project and user ID to see their roles as JSON."},
	{"Show last month's usage by model", "org usage report", "--period last-month --group-by model",
		"Admin key", "See usage by model for activities that support this grouping."},
	{"Upload a file and run a batch", "batches submit", "requests.jsonl --wait --output-dir ./results",
		"API key · paid", "Upload requests.jsonl and save completed results in ./results."},
	{"Extract structured data", "responses create", "--request-file extract.json --answer-only",
		"API key · paid", "Use a JSON schema in extract.json to get a structured answer."},
	{"Generate an image from a prompt", "images generate", `--prompt "A tiny orange robot"`,
		"API key · paid", "Replace the sample prompt to generate an image."},
	{"Check setup for a coding agent", "doctor", "--format json",
		"Offline", "Inspect the CLI configuration as JSON without network requests."},
}

func labelWorkflows(root *cli.Command, candidates []commandsuggest.Candidate, invocation string) {
	byCommand := make(map[string]*commandsuggest.Candidate, len(candidates))
	for i := range candidates {
		byCommand[candidates[i].Command] = &candidates[i]
	}
	for order, workflow := range workflows {
		// A group example can outlive its operation. Require both entries.
		route := invocation + " " + workflow.route
		operation, example := byCommand[route], byCommand[route+" "+workflow.args]
		if operation == nil || example == nil {
			continue
		}
		cmd := operation.HelpCommand(root)
		if cmd == nil || cmd.Hidden || len(cmd.Commands) != 0 || cmd != example.HelpCommand(root) {
			continue
		}
		example.Workflow = &commandsuggest.Workflow{
			Title: workflow.title, Requires: workflow.requires, Detail: workflow.detail, Order: order,
		}
	}
}

// Keep the exact selected example after the picker closes. A command's short
// help can show a different example, including one without --dry-run.
func writeWorkflow(command *cli.Command, out io.Writer, c commandsuggest.Candidate) error {
	w := c.Workflow
	header := fmt.Sprintf("\n%s · %s\n%s\n", w.Title, w.Requires, w.Detail)
	if n, err := io.WriteString(out, header); err != nil {
		return err
	} else if n != len(header) {
		return io.ErrShortWrite
	}
	return commandsuggest.WriteLine(command, out, c.Command)
}
