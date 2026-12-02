package images

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/imageoutput"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type responseSavingKey struct{}

// ResponseImageSaver keeps one invocation's completed tool calls and preview positions.
type ResponseImageSaver struct {
	directory      string
	requestedDir   string
	receipts       []string
	completed      map[string]bool
	previews       map[string]int64
	count          int
	firstError     error
	diagnostics    io.Writer
	mode, protocol string
}

func ResponseSaving(ctx context.Context) *ResponseImageSaver {
	saver, _ := ctx.Value(responseSavingKey{}).(*ResponseImageSaver)
	return saver
}

func ConfigureResponseSaving(root *cli.Command, diagnosticsAllowed func(context.Context) bool) {
	responses := root.Command("responses")
	if responses == nil {
		return
	}
	for _, method := range []string{"create", "retrieve"} {
		command := responses.Command(method)
		if command == nil || command.Action == nil {
			continue
		}
		command.Flags = append(command.Flags, &cli.StringFlag{Name: "image-output-dir", Usage: "Save completed image tool results to an existing `DIRECTORY`. Preserve normal response output."})
		next := command.Action
		command.Action = func(ctx context.Context, cmd *cli.Command) (result error) {
			if !cmd.IsSet("image-output-dir") {
				return next(ctx, cmd)
			}
			requested := cmd.String("image-output-dir")
			if requested == "" {
				return imageSavingFailure("--image-output-dir requires an existing writable directory.", nil)
			}
			directory, err := imageoutput.ResolveDirectory(requested)
			if err != nil {
				return imageSavingFailure("Choose an existing writable directory for --image-output-dir.", err)
			}
			saver := &ResponseImageSaver{directory: directory, requestedDir: requested, completed: map[string]bool{}, previews: map[string]int64{}}
			if diagnosticsAllowed(ctx) && responseImageTerminal(cmd) {
				saver.diagnostics = os.Stderr
				saver.mode, err = storedImageInlineMode(ctx)
				if err != nil {
					saver.mode = "off"
				}
				saver.protocol = imageProgressProtocol(saver.mode, true, os.Getenv)
				switch saver.protocol {
				case "kitty", "iterm-auto", "iterm-konsole":
					var closeOutput func() error
					ctx, closeOutput = terminalimage.PrepareNativeImageOutput(ctx, saver.diagnostics)
					defer func() { result = errors.Join(result, closeOutput()) }()
				}
			}
			actionErr := next(context.WithValue(ctx, responseSavingKey{}, saver), cmd)
			// Keep normal response output together and leave completed paths visible
			// even when a later stream event or file write failed.
			for _, path := range saver.receipts {
				if err := readable.WriteText(saver.diagnostics, "Saved image: "+path); err != nil {
					saver.record(err)
					break
				}
			}
			if saver.firstError == nil {
				return actionErr
			}
			return errors.Join(actionErr, saver.firstError)
		}
	}
}

func responseImageTerminal(cmd *cli.Command) bool {
	root := cmd.Root()
	switch strings.ToLower(root.String("format")) {
	case "", "auto", "text":
		return !root.Bool("raw-output") && !root.Bool("quiet") && !cmd.Bool("answer-only") &&
			root.String("transform") == "" && terminal.IsWriterTerminal(imageCommandWriter(cmd)) && terminal.IsWriterTerminal(os.Stderr)
	default:
		return false
	}
}

// Record the first local failure without interrupting the provider's stream
// or suppressing unrelated text and images. Cancellation still stops the caller.
func (s *ResponseImageSaver) record(err error) {
	if s.firstError == nil {
		s.firstError = err
	}
}

func (s *ResponseImageSaver) SaveOutput(ctx context.Context, response gjson.Result) {
	if output := response.Get("output"); output.IsArray() {
		output.ForEach(func(index, item gjson.Result) bool {
			if ctx.Err() != nil {
				return false
			}
			s.record(s.saveItem(ctx, item, index))
			return true
		})
	}
}

func (s *ResponseImageSaver) ObserveEvent(ctx context.Context, event gjson.Result) {
	switch event.Get("type").String() {
	case "response.image_generation_call.partial_image":
		s.record(s.preview(ctx, event))
	case "response.output_item.done":
		s.record(s.saveItem(ctx, event.Get("item"), event.Get("output_index")))
	case "response.completed", "response.done", "response.incomplete":
		s.SaveOutput(ctx, event.Get("response"))
	}
}

// The API sends the same result in output_item.done and response.completed.
// Resumed streams can supply only one of those events.
func responseImageKeys(id, index gjson.Result) (string, string) {
	idKey, indexKey := "", ""
	if id.Type == gjson.String && id.Str != "" {
		idKey = "id:" + id.Str
	}
	if n, err := strconv.ParseUint(index.String(), 10, 63); index.Type == gjson.Number && err == nil {
		indexKey = "index:" + strconv.FormatUint(n, 10)
	}
	return idKey, indexKey
}

func (s *ResponseImageSaver) saveItem(ctx context.Context, item, index gjson.Result) error {
	if item.Get("type").String() != "image_generation_call" {
		return nil
	}
	status := item.Get("status").String()
	if status != "" && status != "completed" {
		return nil
	}
	idKey, indexKey := responseImageKeys(item.Get("id"), index)
	if s.completed[idKey] || s.completed[indexKey] {
		return nil
	}
	encoded := item.Get("result")
	if encoded.Type != gjson.String || encoded.Str == "" {
		if status == "" && !encoded.Exists() {
			return nil
		}
		return imageSavingFailure("The completed image tool result contains no image data.", nil)
	}
	saved, err := imageoutput.SaveResponseImage(ctx, encoded.Str, s.directory, s.count+1)
	if err != nil {
		return imageSavingFailure("Could not save a completed image tool result. Check the image data and output directory.", err)
	}
	s.count++
	if idKey != "" {
		s.completed[idKey] = true
	}
	if indexKey != "" {
		s.completed[indexKey] = true
	}
	if s.diagnostics == nil {
		return nil
	}
	s.receipts = append(s.receipts, imageReceiptPath(ctx, s.requestedDir, saved.Path))
	_, err = displaySavedImage(ctx, saved, s.diagnostics, s.diagnostics, s.mode)
	return err
}

func (s *ResponseImageSaver) preview(ctx context.Context, event gjson.Result) error {
	if s.protocol == "" {
		return nil
	}
	idKey, indexKey := responseImageKeys(event.Get("item_id"), event.Get("output_index"))
	key := idKey
	if key == "" {
		key = indexKey
	}
	if key == "" || s.completed[idKey] || s.completed[indexKey] {
		return nil
	}
	raw := event.Get("partial_image_index")
	index, err := strconv.ParseInt(raw.String(), 10, 32)
	if raw.Type != gjson.Number || err != nil || index < 0 || index+1 <= s.previews[key] {
		return nil
	}
	s.previews[key] = index + 1
	_, err = (&imageOutputPlan{}).displayEncodedProgress(ctx, event.Get("partial_image_b64"), index, s.diagnostics, s.protocol)
	return err
}
