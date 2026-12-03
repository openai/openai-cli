package images

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commandsuggest"
	"github.com/openai/openai-cli/internal/imageoutput"
	"github.com/openai/openai-cli/internal/modeldefaults"
	clioutput "github.com/openai/openai-cli/internal/output"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// This preset is an exact catalog ID, not a claim about account permissions or
// latest availability. Explicit API output retains the API's own defaults.
const defaultSavedImageModel = modeldefaults.SavedImage

const imageGenerationQuickHelp = `{{$bin := or (index .Root.Metadata "help-invocation") "openai"}}Generate an image
  {{suggest . (printf "%s images generate --prompt \"A tiny orange robot\"" $bin)}}

Run without flags to choose settings
in an interactive terminal. Ctrl+Y opens history. Ctrl+C exits.
Saves to ~/Downloads/gpt-images/.

COMMON OPTIONS
  --model MODEL          Choose a model ID
  --size SIZE            e.g. 1024x1024
  --quality QUALITY      auto, low, medium, high
  --name NAME            Name the saved image
  --output-dir DIRECTORY Save in an existing folder
Size and quality choices depend on the model.

Help: {{suggest . (printf "%s help images generate" $bin)}}
Key setup: {{suggest . (printf "%s help setup" $bin)}}
`

const imageGenerationExample = `images generate --prompt "A tiny cat" --name cat`

const imageGenerationSavingHelp = `EXAMPLE

    openai ` + imageGenerationExample + `

Run without flags to choose settings in a terminal.
After saving, the picker reopens with your settings. Ctrl+C exits.

Saves to ~/Downloads/gpt-images/. Use --output-dir to choose an existing folder.
For API data without saving, use --format json without --name or --output-dir.
`

type imageOutputPlan struct {
	history          *imageHistoryCapture
	historyWarnings  bool
	directory, name  string
	receiptDirectory string
	options          []option.RequestOption
	defaults         map[string]any
	inline           string
	diagnostics      io.Writer
	partialImages    int64
	stopLoading      func()
	loadingPrompt    string
	loadingStage     func(clioutput.LoadingStage)
}

// A private classification carries locally authored guidance through the shared
// error presenter. Causes remain available to errors.Is without printing data.
type SavingError struct {
	message          string
	cause            error
	preserveOnCancel bool
	suggestions      []string
}

func (e *SavingError) Error() string { return e.message }
func (e *SavingError) Unwrap() error { return e.cause }
func imageSavingFailure(message string, cause error, suggestions ...string) error {
	return &SavingError{message: message, cause: cause, suggestions: suggestions}
}

// ReadableMessage registers only explicitly authored recovery commands.
func (e *SavingError) ReadableMessage(command *cli.Command, output ...io.Writer) string {
	return commandsuggest.RenderText(e.message, e.suggestions, func(text string) string {
		return clihelp.SuggestedCommand(command, output, text)
	})
}

// Only path-free saving outcomes opt in; other image errors can include private paths.
func imageSavingResultFailure(message string, cause error) error {
	return &SavingError{message: message, cause: cause, preserveOnCancel: true}
}

func prepareImageSaving(ctx context.Context, command *cli.Command, body gjson.Result) (*imageOutputPlan, bool, error) {
	stream := body.Get("stream")
	streaming := stream.Type == gjson.True
	if err := validateImageGenerationSettings(body); err != nil {
		return nil, false, imageSavingFailure(err.Error(), err)
	}
	openAI := usesOpenAIImagesAPI(command)
	if openAI {
		if err := validateOpenAIImageFormat(body); err != nil {
			return nil, false, imageSavingFailure(err.Error(), err)
		}
	}
	var conflict string
	format := strings.ToLower(command.Root().String("format"))
	switch {
	case format != "" && format != "auto" && format != "text":
		conflict = "an API output format"
	case command.Root().String("transform") != "" || command.Root().Bool("raw-output"):
		conflict = "--transform or --raw-output"
	case body.Get("response_format").String() == "url":
		conflict = "--response-format url"
	}
	if conflict != "" {
		if command.IsSet("name") || command.IsSet("output-dir") {
			return nil, false, imageSavingFailure("--name and --output-dir cannot be combined with "+conflict+"; choose saved images or API output.", nil)
		}
		if body.Get("response_format").String() != "url" && body.Get("partial_images").Int() > 0 && !streaming {
			err := imageSavingFailure("--partial-images needs --stream true for API output.", nil)
			if !stream.Exists() {
				err = clihelp.MissingInput(err)
			}
			return nil, false, err
		}
		return nil, streaming, nil
	}
	partials := body.Get("partial_images").Int()
	if partials > 0 {
		if stream.Exists() && !streaming {
			return nil, false, imageSavingFailure("--partial-images needs streaming; omit --stream or use --stream true.", nil)
		}
		streaming = true
	}
	if streaming && command.IsSet("max-items") && command.Value("max-items").(int64) >= 0 {
		return nil, false, imageSavingFailure("--max-items could stop before the final image; use -1 or omit it when saving, or use --format json for API events.", nil)
	}
	name := command.String("name")
	var stem string
	if command.IsSet("name") {
		var err error
		stem, err = imageoutput.NormalizeName(name)
		if err != nil {
			return nil, false, imageSavingFailure("--name: "+err.Error(), err)
		}
	} else if body.Get("prompt").Type == gjson.String {
		name = imageoutput.NameFromPrompt(body.Get("prompt").String())
		stem = name
	}
	if command.IsSet("output-dir") && command.String("output-dir") == "" {
		return nil, false, imageSavingFailure("--output-dir must name an existing writable directory.", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	directory, err := imageoutput.ResolveDirectory(command.String("output-dir"))
	if err != nil {
		return nil, false, imageSavingFailure("Could not prepare the image output folder. Choose an existing writable directory with --output-dir, or omit it to create ~/Downloads/gpt-images/.", err)
	}
	if err := imageoutput.CheckName(ctx, directory, stem); err != nil {
		return nil, false, imageSavingFailure("Could not use this image filename. Try a shorter --name or another --output-dir.", err)
	}
	plan := &imageOutputPlan{directory: directory, name: name, defaults: make(map[string]any), partialImages: partials}
	if requested := command.String("output-dir"); command.Name == "edit" && requested != "" && !filepath.IsAbs(requested) {
		plan.receiptDirectory = requested
	}
	// File, stdin, and other direct request contents are not display text.
	plan.loadingPrompt, _ = ctx.Value(imagePickerLoadingPromptKey{}).(string)
	plan.history = newImageHistoryCapture(command, body)
	set := func(field string, value any) {
		plan.defaults[field] = value
		plan.options = append(plan.options, option.WithJSONSet(field, value))
	}
	model := body.Get("model")
	if command.Name == "create-variation" {
		if !model.Exists() {
			set("model", "dall-e-2")
		}
		if !body.Get("response_format").Exists() {
			set("response_format", "b64_json")
		}
		if !command.IsSet("name") {
			plan.name = "image-variation"
		}
		return plan, false, nil
	}
	if !model.Exists() && !body.Get("response_format").Exists() {
		set("model", defaultSavedImageModel)
		svgEdit := openAI && command.Name == "edit" && body.Get("output_format").String() == "svg"
		for _, preset := range []struct {
			field string
			value any
		}{
			{"n", 1}, {"size", "auto"}, {"quality", "auto"}, {"output_format", "png"},
			{"background", "auto"}, {"moderation", "auto"}, {"partial_images", 0}, {"stream", false},
		} {
			if preset.field == "moderation" && command.Name == "edit" {
				continue
			}
			if svgEdit && (preset.field == "stream" || preset.field == "partial_images") {
				continue
			}
			if !body.Get(preset.field).Exists() {
				set(preset.field, preset.value)
			}
		}
	} else if (model.String() == "dall-e-2" || model.String() == "dall-e-3") && !body.Get("response_format").Exists() {
		set("response_format", "b64_json")
	}
	if streaming && !body.Get("stream").Exists() {
		set("stream", true)
	}
	return plan, streaming, nil
}

func (p *imageOutputPlan) save(ctx context.Context, response []byte, out io.Writer) error {
	p.setLoadingStage(clioutput.LoadingSaving)
	saved, saveErr := imageoutput.SaveResponse(ctx, response, p.directory, p.name)
	if saveErr == nil && len(saved) > 0 {
		p.setLoadingStage(clioutput.LoadingSaved)
	}
	p.stopLoadingFeedback()
	if len(saved) > 0 {
		if err := p.history.save(ctx, p.defaults, saved, response); err != nil && p.historyWarnings && p.diagnostics != nil && ctx.Err() == nil {
			const warning = "Saved image files. Their local history record could not be written."
			if workspace, _ := ctx.Value(imagePickerWorkspaceKey{}).(*imagePickerWorkspace); workspace != nil {
				workspace.send(imagePickerWorkspaceRows{[]string{warning}})
			} else {
				fmt.Fprintln(p.diagnostics, warning)
			}
		}
	}
	previewOutput := out
	out = clioutput.Writer{Context: context.WithoutCancel(ctx), Sink: out}
	if saveErr != nil {
		message := "The API responded, but no images could be saved. Check the image data and output folder before trying again."
		if len(saved) > 0 {
			message = fmt.Sprintf("Saved %d image(s), but could not save the entire response. The listed files are kept; do not generate those images again.", len(saved))
			saveErr = imageSavingResultFailure(message, saveErr)
		} else {
			saveErr = imageSavingFailure(message, saveErr)
		}
	}
	if workspace, _ := ctx.Value(imagePickerWorkspaceKey{}).(*imagePickerWorkspace); workspace != nil {
		mode := p.inline
		if saveErr != nil {
			mode = "off"
		}
		previewErr := workspace.saved(ctx, saved, mode)
		if previewErr != nil {
			previewErr = imageSavingResultFailure("Images were saved, but the preview could not finish. Use the saved files; no need to generate again.", previewErr)
		}
		return errors.Join(saveErr, previewErr)
	}
	for _, file := range saved {
		// Quoting keeps paths useful without allowing terminal control injection.
		// Still report completed paths if cancellation occurred on a later image.
		path := strconv.Quote(file.Path)
		if p.receiptDirectory != "" && cliterminal.IsWriterTerminal(previewOutput) {
			path = imageReceiptPath(ctx, p.receiptDirectory, file.Path)
		}
		if _, err := fmt.Fprintf(out, "Saved image: %s\n", path); err != nil {
			message := "Images were saved, but their paths could not be printed. Check the output folder before generating again."
			if saveErr != nil {
				message = fmt.Sprintf("Saved %d image(s), but could not save the entire response or print all saved paths. Check the output folder before generating again.", len(saved))
			}
			return imageSavingResultFailure(message, errors.Join(saveErr, err))
		}
	}
	if saveErr != nil {
		return saveErr
	}
	if err := displaySavedImages(ctx, saved, previewOutput, func(file imageoutput.SavedImage) (bool, error) {
		return displaySavedImage(ctx, file, previewOutput, p.diagnostics, p.inline)
	}); err != nil {
		message := "Images were saved, but the preview could not finish. Use the saved files; no need to generate again."
		if errors.Is(err, context.Canceled) {
			message = "Images were saved, but the command was canceled. Use the saved files; no need to generate again."
		}
		return imageSavingResultFailure(message, err)
	}
	return nil
}

// PreserveOnCancel retains guidance about files already saved before cancellation.
func (e *SavingError) PreserveOnCancel() bool { return e.preserveOnCancel }
