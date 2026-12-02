package images

import (
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

// Only command-line references accept shorthand. The embedded request flag
// keeps the existing typed collection for request files and piped JSON/YAML.
type editReferenceFlag struct {
	*requestflag.Flag[[]map[string]any]
}

var imageFileID = regexp.MustCompile(`^file-[A-Za-z0-9_-]+$`)

func (f *editReferenceFlag) Set(name, source string) error {
	var field string
	switch {
	case imageFileID.MatchString(source):
		field = "file_id"
	case strings.HasPrefix(strings.ToLower(source), "https://"):
		u, err := url.ParseRequestURI(source)
		if err != nil || u.Hostname() == "" || strings.IndexFunc(source, unicode.IsSpace) >= 0 {
			return errors.New("supply a valid HTTPS image URL")
		}
		field = "image_url"
	default:
		return f.Flag.Set(name, source)
	}
	// JSON quoting preserves query parameters and prevents YAML reinterpreting the URL.
	object, err := json.Marshal(map[string]string{field: source})
	if err != nil {
		return err
	}
	return f.Flag.Set(name, string(object))
}

// PreparingEdit restricts request union selection to the image edit workflow.
func PreparingEdit(command *cli.Command) bool {
	_, preparing := command.Metadata[imageMultipartMetadata].(*imageMultipartPreparation)
	return command.Name == "edit" && preparing
}

// EditRequestFields retains the original parser. JSON references have no local
// binary fields, even when a mask or markup reference arrives on untrusted stdin.
func EditRequestFields(command *cli.Command, body map[string]any) []cli.Flag {
	if _, references := body["images"]; !references {
		return command.Flags
	}
	fields := make([]cli.Flag, 0, len(command.Flags))
	for _, flag := range command.Flags {
		switch flag.Names()[0] {
		case "image", "mask", "markup":
		default:
			fields = append(fields, flag)
		}
	}
	return fields
}

func EditBodyType(_ *cli.Command, body map[string]any) (requestconfig.BodyContentType, error) {
	if _, references := body["images"]; references {
		return requestconfig.ApplicationJSON, nil
	}
	return requestconfig.MultipartFormEncoded, nil
}

func PreflightEdit(command *cli.Command, body map[string]any) error {
	if usesOpenAIImagesAPI(command) && body["mask"] != nil && body["markup"] != nil {
		return imageSavingFailure("Choose one edit guide: mask or markup.", nil)
	}
	if _, references := body["images"]; !references {
		return nil
	}
	if _, local := body["image"]; local {
		return imageSavingFailure("Choose local --image files or JSON image references for this edit.", nil)
	}
	for _, key := range []string{"mask", "markup"} {
		if value := body[key]; value != nil {
			if _, ok := value.(map[string]any); !ok {
				return imageSavingFailure("Use a mask or markup reference object with JSON image references.", nil)
			}
		}
	}
	return nil
}

// ValidateEditReferences sees resolved JSON values. Errors never contain file
// IDs, URLs, signed query strings or uploaded image bytes.
func ValidateEditReferences(raw []byte) error {
	type ref struct {
		URL    string `json:"image_url"`
		FileID string `json:"file_id"`
	}
	var request struct {
		Images       []ref `json:"images"`
		Mask, Markup *ref
	}
	if err := json.Unmarshal(raw, &request); err != nil || len(request.Images) == 0 {
		return errors.New("supply at least one image reference with image_url or file_id")
	}
	if request.Mask != nil {
		request.Images = append(request.Images, *request.Mask)
	}
	if request.Markup != nil {
		request.Images = append(request.Images, *request.Markup)
	}
	for _, input := range request.Images {
		if (strings.TrimSpace(input.URL) == "") == (strings.TrimSpace(input.FileID) == "") {
			return errors.New("each image reference must specify exactly one of image_url or file_id")
		}
	}
	return nil
}
