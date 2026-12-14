package app

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
	"golang.org/x/text/cases"
)

func storedCompletionFilterFlags() []cli.Flag {
	return []cli.Flag{
		&cli.StringFlag{Name: "from", OnlyOnce: true, Usage: "Include completions created on or after this UTC date (YYYY-MM-DD)."},
		&cli.StringFlag{Name: "to", OnlyOnce: true, Usage: "Include completions created before this UTC date (YYYY-MM-DD)."},
		&cli.StringFlag{Name: "input-contains", OnlyOnce: true,
			Usage: "Find text in stored input messages. Makes additional requests for each remaining completion."},
		&cli.StringFlag{Name: "output-contains", OnlyOnce: true, Usage: "Find text in any assistant response, refusal or audio transcript."},
		&cli.StringFlag{Name: "tool", OnlyOnce: true, Usage: "Match the exact, case-sensitive name of a tool the assistant called."},
		&cli.StringFlag{Name: "tool-call-contains", OnlyOnce: true, Usage: "Find text in a tool call ID, name, arguments or custom input."},
		&cli.BoolFlag{Name: "has-tool-calls", OnlyOnce: true, HideDefault: true,
			Usage: "Include only completions with tool calls."},
		&cli.BoolFlag{Name: "no-tool-calls", OnlyOnce: true, HideDefault: true,
			Usage: "Include only completions without tool calls. Equivalent to --has-tool-calls=false."},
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
	for _, name := range []string{"input-contains", "output-contains", "tool", "tool-call-contains"} {
		if cmd.IsSet(name) && strings.TrimSpace(cmd.String(name)) == "" {
			return f, &commands.LocalError{Message: "Supply nonempty text for --" + name + "."}
		}
	}
	f.input = storedTextFold.String(cmd.String("input-contains"))
	f.output = storedTextFold.String(cmd.String("output-contains"))
	f.tool = cmd.String("tool")
	f.call = storedTextFold.String(cmd.String("tool-call-contains"))
	has, without := cmd.IsSet("has-tool-calls"), cmd.IsSet("no-tool-calls")
	if has || without {
		if has && without {
			return f, &commands.LocalError{Message: "Use either --has-tool-calls or --no-tool-calls."}
		}
		want, exclude := cmd.Bool("has-tool-calls"), "--has-tool-calls=false"
		if without {
			want, exclude = !cmd.Bool("no-tool-calls"), "--no-tool-calls"
		}
		if !want && (f.tool != "" || f.call != "") {
			return f, &commands.LocalError{Message: "Remove " + exclude + " when matching a tool name or call."}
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
		created := storedFields(item, "created")["created"]
		seconds, err := strconv.ParseInt(created.Raw, 10, 64)
		if created.Type != gjson.Number || err != nil {
			return false, &commands.LocalError{Message: "Cannot apply the date filter. A stored completion has a missing or invalid creation timestamp."}
		}
		if (f.from != nil && seconds < *f.from) || (f.to != nil && seconds >= *f.to) {
			return false, nil
		}
	}
	if f.output != "" || f.tool != "" || f.call != "" || f.hasCalls != nil {
		ok, err := f.matchesChoices(storedFields(item, "choices")["choices"])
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
		found, err := messageContains(messages.Current().Result, f.input)
		if err != nil {
			return false, errStoredInputPage
		}
		if found {
			return true, nil
		}
	}
	if errors.Is(messages.Err(), errStoredCompletionPage) {
		return false, errStoredInputPage
	}
	return false, messages.Err()
}

var errStoredInputPage = &commands.LocalError{
	Message: "The API returned an invalid page of stored input messages. Check the response source and retry.",
}

// Reject duplicate keys used to select a record. Otherwise a downstream JSON
// decoder could read a different value. Leave unrelated fields untouched.
func storedFields(object gjson.Result, names ...string) map[string]gjson.Result {
	if !object.IsObject() {
		return nil
	}
	fields := make(map[string]gjson.Result, len(names))
	object.ForEach(func(key, value gjson.Result) bool {
		if slices.Contains(names, key.Str) {
			if _, exists := fields[key.Str]; exists {
				fields = nil
				return false
			}
			fields[key.Str] = value
		}
		return true
	})
	return fields
}

func (f *storedCompletionFilters) matchesChoices(choices gjson.Result) (bool, error) {
	if !choices.IsArray() {
		return false, errStoredCompletionPage
	}
	textMatch := f.output == ""
	checkCalls := f.tool != "" || f.call != "" || f.hasCalls != nil
	foundCall := false
	for _, choice := range choices.Array() {
		message := storedFields(choice, "message")["message"]
		if !message.IsObject() {
			return false, errStoredCompletionPage
		}
		var err error
		if !textMatch {
			textMatch, err = messageContains(message, f.output)
			if err != nil {
				return false, err
			}
		}
		if checkCalls && !foundCall {
			foundCall, err = f.matchesCalls(message)
			if err != nil {
				return false, err
			}
		}
	}
	wantCall := f.hasCalls == nil || *f.hasCalls
	return textMatch && (!checkCalls || foundCall == wantCall), nil
}

func (f *storedCompletionFilters) matchesCalls(message gjson.Result) (bool, error) {
	fields := storedFields(message, "tool_calls", "function_call")
	calls := fields["tool_calls"]
	if fields == nil || (calls.Type != gjson.Null && !calls.IsArray()) {
		return false, errStoredCompletionPage
	}
	for _, call := range calls.Array() {
		// Presence alone does not depend on the tool type or its payload.
		if f.tool == "" && f.call == "" && call.IsObject() {
			return true, nil
		}
		values := storedFields(call, "id", "type", "function", "custom")
		if values == nil {
			return false, errStoredCompletionPage
		}
		detail := values["function"]
		if values["type"].Str == "custom" || (values["type"].Str == "" && detail.Type == gjson.Null) {
			detail = values["custom"]
		}
		if match, err := f.matchesCall(values["id"], detail); err != nil || match {
			return match, err
		}
	}
	if legacy := fields["function_call"]; legacy.Type != gjson.Null {
		return f.matchesCall(gjson.Result{}, legacy)
	}
	return false, nil
}

// Both tool predicates must describe the same call.
func (f *storedCompletionFilters) matchesCall(id, detail gjson.Result) (bool, error) {
	values := storedFields(detail, "name", "arguments", "input")
	name := values["name"]
	if name.Type != gjson.String || !storedOptionalString(id) || !storedOptionalString(values["arguments"]) || !storedOptionalString(values["input"]) {
		return false, errStoredCompletionPage
	}
	if f.tool != "" && name.Str != f.tool {
		return false, nil
	}
	return f.call == "" || textContains(id, f.call) || textContains(name, f.call) ||
		textContains(values["arguments"], f.call) || textContains(values["input"], f.call), nil
}

func messageContains(message gjson.Result, term string) (bool, error) {
	fields := storedFields(message, "content", "refusal", "audio", "content_parts")
	content, parts := fields["content"], fields["content_parts"]
	if fields == nil || (!storedOptionalString(content) && !content.IsArray()) ||
		(parts.Type != gjson.Null && !parts.IsArray()) || !storedOptionalString(fields["refusal"]) {
		return false, errStoredCompletionPage
	}
	if textContains(content, term) || textContains(fields["refusal"], term) {
		return true, nil
	}
	if audio := fields["audio"]; audio.Type != gjson.Null {
		info := storedFields(audio, "transcript")
		if info == nil || !storedOptionalString(info["transcript"]) {
			return false, errStoredCompletionPage
		}
		if textContains(info["transcript"], term) {
			return true, nil
		}
	}
	for _, array := range []gjson.Result{content, parts} {
		if !array.IsArray() {
			continue
		}
		for _, part := range array.Array() {
			fields := storedFields(part, "type", "text", "refusal")
			if fields["type"].Type != gjson.String {
				return false, errStoredCompletionPage
			}
			var text gjson.Result
			switch fields["type"].Str {
			case "text", "input_text", "output_text":
				text = fields["text"]
			case "refusal":
				text = fields["refusal"]
			default:
				continue
			}
			if text.Type != gjson.String {
				return false, errStoredCompletionPage
			}
			if textContains(text, term) {
				return true, nil
			}
		}
	}
	return false, nil
}

func storedOptionalString(value gjson.Result) bool {
	return value.Type == gjson.Null || value.Type == gjson.String
}

var storedTextFold = cases.Fold()

func textContains(value gjson.Result, foldedTerm string) bool {
	return value.Type == gjson.String && strings.Contains(storedTextFold.String(value.Str), foldedTerm)
}
