package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// A repeated local path flag uses the same help and completion as other file inputs.
type decisionImageFlag struct{ cli.StringSliceFlag }

func (*decisionImageFlag) IsFileInput() bool { return true }

func configureDecisionsReplay(root *cli.Command) {
	group := root.Command("decisions")
	if group == nil {
		return
	}
	create := group.Command("create")
	if create == nil {
		return
	}
	request.EnableRequestFile(create)
	request.RequestFileFlag(create).Usage += " Keep @ strings in the request literal."
	create.DisableSliceFlagSeparator = true // A comma can be part of a filename.
	image := &decisionImageFlag{cli.StringSliceFlag{
		Name:      "image",
		Usage:     "Supply one local file per missing image in --request-file. List input images first, then question images.",
		TakesFile: true,
	}}
	// Keep --image next to --request-file in the short help.
	create.Flags = append([]cli.Flag{image}, create.Flags...)
}

// Only the two image positions exported by Playground can consume a path.
// A URL, filename or nested object inside user-supplied JSON never selects a file.
func restoreDecisionImages(ctx context.Context, body any, paths []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	fields, _ := body.(map[string]any)
	var slots []map[string]any
	for _, source := range [][2]string{{"input", "content"}, {"questions", "instructions"}} {
		items, _ := fields[source[0]].([]any)
		for _, item := range items {
			obj, _ := item.(map[string]any)
			parts, _ := obj[source[1]].([]any)
			for _, part := range parts {
				if err := ctx.Err(); err != nil {
					return err
				}
				image, _ := part.(map[string]any)
				url, _ := image["image_url"].(string)
				if image["type"] == "input_image" && strings.HasPrefix(url, "data:image/") && strings.HasSuffix(url, ";base64,...") {
					slots = append(slots, image)
				}
			}
		}
	}
	if len(slots) != len(paths) {
		if len(slots) == 0 {
			return &commands.LocalError{Message: "This request has no missing images. Remove --image."}
		}
		return &commands.LocalError{Message: fmt.Sprintf("Supply one --image per missing image. Expected %d, got %d. List input images first, then question images.", len(slots), len(paths))}
	}
	for i, slot := range slots {
		url, err := decisionImageURL(ctx, paths[i], slot["image_url"].(string), i+1)
		if err != nil {
			return err
		}
		slot["image_url"] = url
	}
	return nil
}

func decisionImageURL(ctx context.Context, path, placeholder string, position int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	kind := strings.TrimSuffix(strings.TrimPrefix(placeholder, "data:"), ";base64,...")
	var result strings.Builder
	result.WriteString(strings.TrimSuffix(placeholder, "..."))
	encoder := base64.NewEncoder(base64.StdEncoding, &result)
	err := images.CopyAttachmentImage(ctx, encoder, path, kind)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || encoder.Close() != nil {
		return "", &commands.LocalError{Message: fmt.Sprintf("Check --image %d. Use a readable PNG, JPEG or WebP file matching the request. Keep it unchanged during replay.", position)}
	}
	return result.String(), nil
}
