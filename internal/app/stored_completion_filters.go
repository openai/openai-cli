package app

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func storedCompletionFilterFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "from", OnlyOnce: true, Usage: "Include completions created on or after this UTC date (YYYY-MM-DD)."},
		&cli.StringFlag{Name: "to", OnlyOnce: true, Usage: "Include completions created before this UTC date (YYYY-MM-DD)."},
		&cli.StringFlag{Name: "input-contains", Aliases: []string{"search"}, OnlyOnce: true,
			Usage: "Find text in stored input messages. Makes additional requests for each remaining completion."},
		&cli.StringFlag{Name: "output-contains", OnlyOnce: true, Usage: "Find text in any assistant response, refusal or audio transcript."},
		&cli.StringFlag{Name: "tool", OnlyOnce: true, Usage: "Match the exact, case-sensitive name of a tool the assistant called."},
		&cli.StringFlag{Name: "tool-call", OnlyOnce: true, Usage: "Find text in a tool call ID, name, arguments or custom input."},
		&cli.BoolFlag{Name: "has-tool-calls", OnlyOnce: true, HideDefault: true,
			Usage: "Require a tool call. Use --has-tool-calls=false to exclude calls. Omit this flag to include both."},
	}
}

// Local filters never enter the API query. Each accepted record is written
// unchanged, even when only one choice or one message matched.
type storedCompletionFilters struct {
	from, to                  *int64
	input, output, tool, call string
	hasCalls                  *bool
	messageOptions            []option.RequestOption
}

func storedCompletionFiltersFromFlags(cmd *cli.Command) (storedCompletionFilters, error) {
	var f storedCompletionFilters
	for _, name := range []string{"input-contains", "output-contains", "tool", "tool-call"} {
		if cmd.IsSet(name) && strings.TrimSpace(cmd.String(name)) == "" {
			return f, &commands.LocalError{Message: "Supply nonempty text for --" + name + "."}
		}
	}
	f.input = strings.ToLower(cmd.String("input-contains"))
	f.output = strings.ToLower(cmd.String("output-contains"))
	f.tool = cmd.String("tool")
	f.call = strings.ToLower(cmd.String("tool-call"))
	if cmd.IsSet("has-tool-calls") {
		want := cmd.Bool("has-tool-calls")
		if !want && (f.tool != "" || f.call != "") {
			return f, &commands.LocalError{Message: "Remove --has-tool-calls=false when matching a tool name or call."}
		}
		f.hasCalls = &want
	}
	for _, name := range []string{"from", "to"} {
		if !cmd.IsSet(name) {
			continue
		}
		date, err := time.Parse(time.DateOnly, cmd.String(name))
		if err != nil {
			return f, &commands.LocalError{Message: "Use a UTC date in YYYY-MM-DD format for --" + name + "."}
		}
		seconds := date.Unix()
		if name == "from" {
			f.from = &seconds
		} else {
			f.to = &seconds
		}
	}
	if f.from != nil && f.to != nil && *f.from >= *f.to {
		return f, &commands.LocalError{Message: "Choose a --to date after --from. The end date is exclusive."}
	}
	if f.input != "" {
		// Reuse the authenticated client and literal header overrides, but not
		// the outer query, stdin or completion cursor.
		headers, err := request.Headers(cmd)
		if err != nil {
			return f, err
		}
		f.messageOptions = request.HeaderOptions(headers)
	}
	return f, nil
}

func (f *storedCompletionFilters) matches(records *storedCompletionRecords, item gjson.Result) (bool, error) {
	if f.from != nil || f.to != nil {
		created := item.Get("created")
		seconds, err := strconv.ParseInt(created.Raw, 10, 64)
		if created.Type != gjson.Number || err != nil {
			return false, &commands.LocalError{Message: "Cannot apply the date filter. A stored completion has a missing or invalid creation timestamp."}
		}
		if (f.from != nil && seconds < *f.from) || (f.to != nil && seconds >= *f.to) {
			return false, nil
		}
	}
	if f.output != "" || f.tool != "" || f.call != "" || f.hasCalls != nil {
		ok, err := f.matchesChoices(item.Get("choices"))
		if err != nil || !ok {
			return false, err
		}
	}
	if f.input == "" {
		return true, nil
	}

	// Fetch input only for candidates that passed every cheaper check.
	messages := records.inputMessages(item.Get("id").Str, f.messageOptions)
	for messages.Next() {
		if messageContains(messages.Current().Result, f.input) {
			return true, nil
		}
	}
	if err := messages.Err(); err != nil {
		if errors.Is(err, errStoredCompletionPage) {
			return false, &commands.LocalError{Message: "The API returned an invalid page of stored input messages. Check the response source and retry."}
		}
		return false, err
	}
	return false, nil
}

func (f *storedCompletionFilters) matchesChoices(choices gjson.Result) (bool, error) {
	if !choices.IsArray() {
		return false, errStoredCompletionPage
	}
	textMatch := f.output == ""
	callMatch := f.tool == "" && f.call == ""
	hasCalls := false
	for _, choice := range choices.Array() {
		message := choice.Get("message")
		if !message.IsObject() {
			return false, errStoredCompletionPage
		}
		if !textMatch {
			textMatch = messageContains(message, f.output)
		}
		if callMatch && f.hasCalls == nil {
			continue
		}
		calls := message.Get("tool_calls")
		if calls.Exists() && calls.Type != gjson.Null && !calls.IsArray() {
			return false, errStoredCompletionPage
		}
		for _, call := range calls.Array() {
			if !call.IsObject() {
				return false, errStoredCompletionPage
			}
			hasCalls = true
			detail := call.Get("function")
			if !detail.Exists() {
				detail = call.Get("custom")
			}
			callMatch = callMatch || f.matchesCall(call.Get("id"), detail)
		}
		if legacy := message.Get("function_call"); legacy.Exists() && legacy.Type != gjson.Null {
			if !legacy.IsObject() {
				return false, errStoredCompletionPage
			}
			hasCalls = true
			callMatch = callMatch || f.matchesCall(gjson.Result{}, legacy)
		}
	}
	return textMatch && callMatch && (f.hasCalls == nil || hasCalls == *f.hasCalls), nil
}

// Both tool predicates must describe the same call.
func (f *storedCompletionFilters) matchesCall(id, detail gjson.Result) bool {
	name := detail.Get("name")
	if f.tool != "" && name.Str != f.tool {
		return false
	}
	return f.call == "" || textContains(id, f.call) || textContains(name, f.call) ||
		textContains(detail.Get("arguments"), f.call) || textContains(detail.Get("input"), f.call)
}

func messageContains(message gjson.Result, term string) bool {
	content := message.Get("content")
	if textContains(content, term) || textContains(message.Get("refusal"), term) || textContains(message.Get("audio.transcript"), term) {
		return true
	}
	for _, parts := range []gjson.Result{content, message.Get("content_parts")} {
		if !parts.IsArray() {
			continue
		}
		for _, part := range parts.Array() {
			switch part.Get("type").Str {
			case "text", "input_text", "output_text":
				if textContains(part.Get("text"), term) {
					return true
				}
			case "refusal":
				if textContains(part.Get("refusal"), term) {
					return true
				}
			}
		}
	}
	return false
}

func textContains(value gjson.Result, lowerTerm string) bool {
	return value.Type == gjson.String && strings.Contains(strings.ToLower(value.Str), lowerTerm)
}
