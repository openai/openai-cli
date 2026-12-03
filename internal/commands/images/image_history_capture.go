package images

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/imageoutput"
	"github.com/openai/openai-cli/internal/request"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type imageHistoryCapture struct {
	store         imageHistoryStore
	entry         imageHistoryEntry
	streamRevised string
}

var imageRecipeFields = []string{"prompt", "model", "size", "quality", "n", "background", "output_format", "output_compression", "input_fidelity", "complexity", "frame_count", "frame_duration_ms", "stream", "partial_images", "response_format", "moderation", "style"}

func newImageHistoryCapture(command *cli.Command, body gjson.Result) *imageHistoryCapture {
	if os.Getenv("OPENAI_IMAGE_HISTORY") == "off" {
		return nil
	}
	store, err := imageHistoryFor(command)
	if err != nil {
		return nil
	}
	request := make(map[string]json.RawMessage)
	entry := imageHistoryEntry{Request: request, Operation: command.Name}
	for _, name := range imageRecipeFields {
		if value := body.Get(name); value.Exists() {
			if value.Type == gjson.JSON {
				entry.IncompleteRecipe = true
				continue
			}
			request[name] = json.RawMessage(value.Raw)
		}
	}
	if svg := body.Get("svg"); svg.IsObject() {
		fields := map[string]any{}
		if v := svg.Get("model"); v.Type == gjson.String {
			fields["model"] = v.String()
		}
		if v := svg.Get("reasoning.effort"); v.Type == gjson.String {
			fields["reasoning"] = map[string]string{"effort": v.String()}
		}
		request["svg"], _ = json.Marshal(fields)
	}
	// Read only explicit local filenames. Stdin/remote references may contain private URLs.
	if command.Name != "generate" {
		var files []string
		switch images := command.Value("image").(type) {
		case string: // Variations take one image.
			files = []string{images}
		case []string: // Edits can take multiple images.
			files = images
		}
		var paths []string
		for _, name := range files {
			if p, ok := historySourcePath(name); ok {
				paths = append(paths, p)
			} else {
				entry.IncompleteRecipe = true
			}
		}
		if len(paths) > 0 {
			request["image"], _ = json.Marshal(paths)
		} else {
			entry.IncompleteRecipe = true
		}
		for _, name := range []string{"markup", "mask"} {
			if command.IsSet(name) {
				if p, ok := historySourcePath(command.String(name)); ok {
					request[name], _ = json.Marshal(p)
				} else {
					entry.IncompleteRecipe = true
				}
			}
		}
	}
	return &imageHistoryCapture{store: store, entry: entry}
}

// Keep only the documented author settings. Multipart values can include
// upload readers. A partial capture must never become an executable recipe.
func (e *imageHistoryEntry) captureMultipartSVG(value any) {
	options, ok := value.(map[string]any)
	if !ok {
		e.IncompleteRecipe = true
		return
	}
	fields := map[string]any{}
	if model, ok := options["model"].(string); ok {
		fields["model"] = model
	}
	if reasoning, ok := options["reasoning"].(map[string]any); ok {
		safeReasoning := map[string]any{}
		if effort, exists := reasoning["effort"]; exists {
			switch effort.(type) {
			case string, nil:
				safeReasoning["effort"] = effort
			}
		}
		fields["reasoning"] = safeReasoning
		if len(safeReasoning) != len(reasoning) {
			e.IncompleteRecipe = true
		}
	}
	if len(fields) != len(options) {
		e.IncompleteRecipe = true
	}
	e.Request["svg"], _ = json.Marshal(fields)
}

// Never open or consume upload readers when collecting optional history.
func (c *imageHistoryCapture) multipartSettings(body map[string]any) {
	if svg := body["svg"]; svg != nil {
		c.entry.captureMultipartSVG(svg)
	}
	for _, name := range []string{"mask", "markup"} {
		if body[name] != nil && c.entry.Request[name] == nil {
			c.entry.IncompleteRecipe = true
		}
	}
	if actual, ok := body["image"].([]any); ok {
		var paths []string
		_ = json.Unmarshal(c.entry.Request["image"], &paths)
		if len(paths) != len(actual) {
			c.entry.IncompleteRecipe = true
		}
	}
	for _, key := range imageRecipeFields {
		if _, ok := c.entry.Request[key]; ok {
			continue
		}
		v, ok := body[key]
		if !ok {
			continue
		}
		switch v.(type) {
		case string, int, int64, float64, bool, json.Number, json.RawMessage, nil:
			c.entry.Request[key], _ = json.Marshal(v)
		default:
			c.entry.IncompleteRecipe = true
		}
	}
}
func historySourcePath(name string) (string, bool) {
	if name == "" || request.IsStdinPath(name) || name == "@-" || strings.Contains(name, "://") || strings.HasPrefix(name, "data:") {
		return "", false
	}
	p, err := filepath.Abs(name)
	return p, err == nil && utf8.ValidString(p)
}
func (c *imageHistoryCapture) save(ctx context.Context, defaults map[string]any, files []imageoutput.SavedImage, response []byte) error {
	if c == nil || len(files) == 0 {
		return nil
	}
	e := c.entry
	for key, value := range defaults {
		e.Request[key], _ = json.Marshal(value)
	}
	// Only numeric token counts belong in metadata. Custom provider response bodies can include unrelated fields.
	usage := gjson.GetBytes(response, "usage")
	if usage.IsObject() {
		e.Usage = historyUsage(usage)
	}
	for _, file := range files {
		variant := imageHistoryFile{Path: file.Path, SHA256: hex.EncodeToString(file.SHA256[:]), RevisedPrompt: file.RevisedPrompt}
		if variant.RevisedPrompt == "" {
			variant.RevisedPrompt = c.streamRevised
		}
		e.Files = append(e.Files, variant)
	}
	return c.store.record(ctx, e)
}
func historyUsage(obj gjson.Result) json.RawMessage {
	fields := make(map[string]json.RawMessage)
	obj.ForEach(func(key, value gjson.Result) bool {
		name := key.String()
		if strings.HasSuffix(name, "_tokens") && value.Type == gjson.Number {
			fields[name] = json.RawMessage(value.Raw)
		} else if (strings.HasSuffix(name, "_tokens_details") || name == "svg_usage") && value.IsObject() {
			if child := historyUsage(value); len(child) > 0 {
				fields[name] = child
			}
		}
		return true
	})
	if len(fields) == 0 {
		return nil
	}
	raw, _ := json.Marshal(fields)
	return raw
}
