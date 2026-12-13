// Package decisions owns the terminal editor for Decisions requests.
package decisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/input"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-cli/internal/terminal"
)

type draft struct {
	model      string
	input      content
	questions  []question
	source     string
	changed    bool
	message    bool
	shell      string
	invocation string
}

type content struct {
	text            string
	photos          []attachment
	parts, textPart bool
}

type attachment struct {
	path, kind, url string
}

type question struct {
	kind, name   string
	instructions content
	options      []option
}

type option struct {
	label, description string
	hasDescription     bool
}

func newQuestion() question {
	return question{kind: "choice", options: make([]option, 2)}
}

var unsupported = errors.New("The editor supports one user input, text choices and labeled score levels. Use decisions create --request-file for other requests.")

func problem(message string) error { return &commands.LocalError{Message: message} }

// Load only fields the editor can display and send. Never drop an unrecognized
// field or interpret a string in the document as a local path.
func loadDraft(ctx context.Context, path string) (draft, error) {
	if path == "-" {
		return draft{}, problem("The editor needs a regular file. Use ./- for a file named - or decisions create --request-file - for stdin.")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return draft{}, problem("Use a readable regular JSON or YAML file with --request-file.")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return draft{}, problem("Cannot open --request-file. Check its permissions.")
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return draft{}, problem("The request file changed. Select it again.")
	}
	data, err := io.ReadAll(io.LimitReader(input.NewBorrowedFileReader(ctx, file), info.Size()))
	if ctx.Err() != nil {
		return draft{}, ctx.Err()
	}
	after, statErr := file.Stat()
	if err != nil || statErr != nil || int64(len(data)) != info.Size() || after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		return draft{}, problem("Cannot read a stable request file. Keep it unchanged while opening.")
	}
	fields, err := requestflag.UnmarshalRequestObjectContext(ctx, data)
	if ctx.Err() != nil {
		return draft{}, ctx.Err()
	}
	if err != nil {
		return draft{}, problem("Use one valid JSON or YAML object with --request-file.")
	}
	d, err := parseDraft(fields)
	if err != nil {
		return draft{}, problem(err.Error())
	}
	d.source = path
	return d, nil
}

func parseDraft(body map[string]any) (draft, error) {
	model, ok := body["model"].(string)
	qs, _ := body["questions"].([]any)
	if !ok || len(body) != 3 || len(qs) == 0 || len(qs) > 400 {
		return draft{}, unsupported
	}
	user := body["input"]
	messages, message := user.([]any)
	if message {
		if len(messages) != 1 {
			return draft{}, unsupported
		}
		msg, _ := messages[0].(map[string]any)
		if len(msg) != 2 || msg["role"] != "user" {
			return draft{}, unsupported
		}
		user = msg["content"]
	}
	in, err := parseContent(user)
	if err != nil {
		return draft{}, err
	}
	d := draft{model: model, input: in, message: message}
	for _, item := range qs {
		src, _ := item.(map[string]any)
		kind, _ := src["type"].(string)
		q := newQuestion()
		q.kind = kind
		q.instructions, err = parseContent(src["instructions"])
		if err != nil {
			return draft{}, err
		}
		expected := 2
		if name, has := src["name"]; has {
			q.name, ok = name.(string)
			if !ok || q.name == "" {
				return draft{}, unsupported
			}
			expected++
		}
		switch kind {
		case "predicate":
		case "choice", "score":
			key, label := optionKeys(kind)
			values, _ := src[key].([]any)
			if len(values) < 2 {
				return draft{}, unsupported
			}
			expected++
			q.options = nil
			for _, v := range values {
				pair, _ := v.(map[string]any)
				s, ok := pair[label].(string)
				description, has := pair["description"].(string)
				if !ok || (has && len(pair) != 2) || (!has && len(pair) != 1) {
					return draft{}, unsupported
				}
				q.options = append(q.options, option{s, description, has})
			}
		default:
			return draft{}, unsupported
		}
		if len(src) != expected {
			return draft{}, unsupported
		}
		d.questions = append(d.questions, q)
	}
	return d, nil
}

func parseContent(v any) (content, error) {
	if s, ok := v.(string); ok {
		return content{text: s}, nil
	}
	parts, _ := v.([]any)
	if len(parts) == 0 {
		return content{}, unsupported
	}
	c := content{parts: true}
	for i, v := range parts {
		p, _ := v.(map[string]any)
		if len(p) != 2 {
			return c, unsupported
		}
		switch p["type"] {
		case "input_text":
			text, ok := p["text"].(string)
			if !ok || i != 0 {
				return c, unsupported
			}
			c.text = text
			c.textPart = true
		case "input_image":
			raw, _ := p["image_url"].(string)
			prefix, encoded, ok := strings.Cut(raw, ";base64,")
			if !ok || (prefix != "data:image/png" && prefix != "data:image/jpeg" && prefix != "data:image/webp") {
				return c, unsupported
			}
			photo := attachment{kind: strings.TrimPrefix(prefix, "data:")}
			if encoded != "..." {
				photo.url = raw
			}
			c.photos = append(c.photos, photo)
		default:
			return c, unsupported
		}
	}
	return c, nil
}

func optionKeys(kind string) (string, string) {
	if kind == "score" {
		return "levels", "label"
	}
	return "choices", "value"
}

func (d *draft) slots() []*attachment {
	var slots []*attachment
	for i := range d.input.photos {
		slots = append(slots, &d.input.photos[i])
	}
	for i := range d.questions {
		for j := range d.questions[i].instructions.photos {
			slots = append(slots, &d.questions[i].instructions.photos[j])
		}
	}
	return slots
}

func (a *attachment) attach(ctx context.Context, path string) error {
	url, err := images.AttachmentURL(ctx, path, a.kind)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return problem("Select a readable PNG, JPEG or WebP matching this slot. Keep it unchanged while loading.")
	}
	a.path, a.url = path, url
	return nil
}

func attachPaths(ctx context.Context, pages []requestPage, paths []string) error {
	for i := range pages {
		for _, a := range pages[i].d.slots() {
			if a.url != "" || len(paths) == 0 {
				continue
			}
			if err := a.attach(ctx, paths[0]); err != nil {
				return err
			}
			paths = paths[1:]
		}
	}
	if len(paths) > 0 {
		return problem("Too many --playground-image files. Supply one per missing image.")
	}
	return nil
}

func (c content) value(replay bool) any {
	if len(c.photos) == 0 && !c.parts {
		return c.text
	}
	parts := []any{}
	if c.text != "" || c.textPart {
		parts = append(parts, map[string]any{"type": "input_text", "text": c.text})
	}
	for _, photo := range c.photos {
		url := photo.url
		if replay {
			prefix, _, ok := strings.Cut(url, ",")
			if !ok {
				prefix = "data:" + photo.kind + ";base64"
			}
			url = prefix + ",..."
		}
		parts = append(parts, map[string]any{"type": "input_image", "image_url": url})
	}
	return parts
}

func (d *draft) validate() error {
	if strings.TrimSpace(d.model) == "" {
		return errors.New("Select a model first.")
	}
	if strings.TrimSpace(d.input.text) == "" && len(d.input.photos) == 0 {
		return errors.New("Enter some input text or attach an image.")
	}
	for n, a := range d.slots() {
		if a.url == "" {
			return fmt.Errorf("Select a file for missing image %d.", n+1)
		}
	}
	for i, q := range d.questions {
		if strings.TrimSpace(q.instructions.text) == "" && len(q.instructions.photos) == 0 {
			return fmt.Errorf("Add instructions to question %d.", i+1)
		}
		if q.kind == "predicate" {
			continue
		}
		if q.kind == "score" && len(q.options) > 10 {
			return fmt.Errorf("Question %d accepts up to 10 levels.", i+1)
		}
		if q.kind == "choice" && len(q.options) > 255 {
			return fmt.Errorf("Question %d accepts up to 255 choices.", i+1)
		}
		seen := map[string]bool{}
		for j, v := range q.options {
			if strings.TrimSpace(v.label) == "" {
				return fmt.Errorf("Question %d needs a label for item %d.", i+1, j+1)
			}
			if q.kind == "choice" && seen[v.label] {
				return fmt.Errorf("Give each choice in question %d a unique value.", i+1)
			}
			seen[v.label] = true
		}
	}
	return nil
}

func (d *draft) request(replay bool) ([]byte, error) {
	if !replay {
		if err := d.validate(); err != nil {
			return nil, err
		}
	}
	in := d.input.value(replay)
	if d.message || len(d.input.photos) > 0 {
		in = []any{map[string]any{"role": "user", "content": in}}
	}
	questions := make([]any, 0, len(d.questions))
	for _, q := range d.questions {
		fields := map[string]any{"instructions": q.instructions.value(replay), "type": q.kind}
		if q.name != "" {
			fields["name"] = q.name
		}
		if q.kind != "predicate" {
			key, label := optionKeys(q.kind)
			choices := make([]any, 0, len(q.options))
			for _, v := range q.options {
				item := map[string]any{label: v.label}
				if v.description != "" || v.hasDescription {
					item["description"] = v.description
				}
				choices = append(choices, item)
			}
			fields[key] = choices
		}
		questions = append(questions, fields)
	}
	return json.Marshal(map[string]any{"model": d.model, "input": in, "questions": questions})
}

// Show only replay operands. Never include global flags, prompts or data URLs.
func (d *draft) command() string {
	path := d.source
	if path == "" || d.changed {
		path = "-"
	}
	args := []string{"decisions", "create", "--request-file", path}
	for _, a := range d.slots() {
		if a.path != "" {
			args = append(args, "--playground-image", a.path)
		}
	}
	shell := d.shell
	if shell == "" {
		shell = "bash"
	}
	cmd := terminal.FormatCommand(args, shell)
	if cmd == "" {
		return ""
	}
	if d.invocation != "" {
		cmd = d.invocation + strings.TrimPrefix(cmd, "openai")
	}
	return cmd
}

// The full command appears only on an explicit request. Supply edited text as
// literal JSON, with local images represented by placeholders, never file bytes.
func (d *draft) replayCommand() string {
	cmd := d.command()
	if cmd == "" {
		return "This shell cannot quote the file path safely. Run the request from the editor."
	}
	if d.source != "" && !d.changed {
		return cmd
	}
	for _, a := range d.slots() {
		if a.path == "" {
			return "This request contains embedded image data. Run it from the editor to keep those bytes out of shell history."
		}
	}
	body, err := d.request(true)
	if err != nil {
		return "Complete the request before previewing its command."
	}
	quote := terminal.ShellQuoter(d.shell)
	if quote == nil {
		quote = terminal.ShellQuote
	}
	prefix := "printf '%s\\n' "
	if d.shell == "pwsh" {
		prefix = ""
	}
	return prefix + quote(string(body)) + " | " + cmd
}
