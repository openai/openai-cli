package app

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"strings"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/commands/images"
	"github.com/openai/openai-cli/internal/input"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// A repeated local path flag uses the same help and completion as other file inputs.
type playgroundImageFlag struct{ cli.StringSliceFlag }

func (*playgroundImageFlag) IsFileInput() bool { return true }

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
	create.Flags = append(create.Flags, &playgroundImageFlag{cli.StringSliceFlag{
		Name:      "playground-image",
		Usage:     "Fill a Playground image placeholder from a local file with --request-file. Repeat in input order, then question order.",
		TakesFile: true,
	}})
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
		return &commands.LocalError{Message: fmt.Sprintf("Found %d Playground image placeholders and %d files. Supply one --playground-image per placeholder, input first, then questions.", len(slots), len(paths))}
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
	failure := &commands.LocalError{Message: fmt.Sprintf("Check --playground-image %d. Use a readable PNG, JPEG or WebP file matching the export.", position)}
	file, kind, err := images.OpenAttachmentImage(path)
	if err != nil {
		return "", failure
	}
	defer file.Close()
	prefix := "data:" + kind + ";base64,"
	if placeholder != prefix+"..." {
		return "", failure
	}
	var result strings.Builder
	result.WriteString(prefix)
	encoder := base64.NewEncoder(base64.StdEncoding, &result)
	_, err = io.Copy(encoder, input.NewBorrowedFileReader(ctx, file))
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil || encoder.Close() != nil {
		return "", failure
	}
	return result.String(), nil
}
