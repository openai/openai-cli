package main

import (
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMainHelpCompleteImageExamples(t *testing.T) {
	payload := imageGenerationPNG(t)
	for _, tc := range []struct {
		helpTopic, operation, example string
		args                          []string
	}{
		{"generate", "generate", `openai images generate --prompt "A tiny cat" --name cat`, []string{"--prompt", "A tiny cat", "--name", "cat"}},
		{"edit", "edit", `openai images edit --image "photo.png" --prompt "Make the sky purple" --name purple-sky`, []string{"--image", "photo.png", "--prompt", "Make the sky purple", "--name", "purple-sky"}},
		{"edit", "edit", `openai images edit --reference file-demo --prompt "Make the sky purple"`, []string{"--reference", "file-demo", "--prompt", "Make the sky purple"}},
		{"create-variation", "edit", `openai images edit --image "photo.png" --prompt "Create a variation of this image" --name variation`, []string{"--image", "photo.png", "--prompt", "Create a variation of this image", "--name", "variation"}},
	} {
		t.Run(tc.example, func(t *testing.T) {
			argsHelp := []string{"openai", "images", tc.helpTopic, "--help"}
			if tc.args[0] == "--reference" {
				// Compact help leads with the local image. Full help also shows uploaded images.
				argsHelp = []string{"openai", "help", "--all", "images", tc.helpTopic}
			}
			help := runMainDispatch(t, "bash", argsHelp...)
			if help.code != 0 || help.stderr != "" || !strings.Contains(help.stdout, tc.example) {
				t.Fatalf("incomplete help example: %+v", help)
			}
			if tc.helpTopic == "edit" && tc.args[0] == "--image" && (!strings.Contains(help.stdout, "--image=PATH") || !strings.Contains(help.stdout, "preserve your source image")) {
				t.Fatalf("edit help must identify the input path and preserve the source: %s", help.stdout)
			}
			if tc.helpTopic == "create-variation" {
				if !strings.Contains(help.stdout, "retired and no longer available") {
					t.Fatalf("the replacement example must explain why it uses images edit: %s", help.stdout)
				}
				full := runMainDispatch(t, "bash", "openai", "help", "--all", "images", tc.helpTopic)
				if full.code != 0 || full.stderr != "" || !strings.Contains(full.stdout, "your image's path") {
					t.Fatalf("the full replacement example must explain its source path: %+v", full)
				}
			}
			source := filepath.Join(t.TempDir(), "photo.png")
			file, err := os.Create(source)
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(file, image.NewNRGBA(image.Rect(0, 0, 256, 256)))
			closeErr := file.Close()
			if err != nil || closeErr != nil {
				t.Fatalf("source image: %v, %v", err, closeErr)
			}
			args := append([]string{"images", tc.operation}, tc.args...)
			for i, arg := range args {
				if arg == "photo.png" {
					args[i] = source
				}
			}
			requests := make(chan int, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count := 1
				if tc.operation == "generate" {
					var body map[string]any
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["prompt"] != "A tiny cat" {
						t.Errorf("example prompt changed: %v, %v", body, err)
					}
					count = int(body["n"].(float64))
				} else if tc.args[0] == "--reference" {
					var body struct {
						Images []struct {
							FileID string `json:"file_id"`
						}
						Prompt string
					}
					if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Images) != 1 || body.Images[0].FileID != "file-demo" || body.Prompt != "Make the sky purple" {
						t.Errorf("unexpected reference edit request: %+v, %v", body, err)
					}
				} else {
					got := readImageUpload(t, r)
					if len(got.files) != 1 {
						t.Errorf("source image missing from example: %v", got.files)
					}
				}
				requests <- count
				data := make([]map[string]string, count)
				for i := range data {
					data[i] = map[string]string{"b64_json": base64.StdEncoding.EncodeToString(payload)}
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]any{"created": 17, "data": data})
			}))
			defer server.Close()
			home := t.TempDir()
			result := runImageGeneration(t, server, home, "", args...)
			if result.code != 0 || result.stderr != "" {
				t.Fatalf("documented example failed: %+v", result)
			}
			count := <-requests
			assertImageGenerationFiles(t, filepath.Join(home, "Downloads", "gpt-images"), result.stdout, count, payload)
		})
	}
}

func TestMainHelpImagePagesAreComplete(t *testing.T) {
	for _, operation := range []string{"generate", "edit", "create-variation", "preview"} {
		t.Run(operation, func(t *testing.T) {
			got := runMainDispatch(t, "bash", "openai", "help", "--all", "images", operation)
			if got.code != 0 || got.stderr != "" {
				t.Fatalf("full help failed: %+v", got)
			}
			for _, heading := range []string{"SYNOPSIS", "EXAMPLES", "FLAGS", "GLOBAL FLAGS"} {
				if !strings.Contains(got.stdout, heading) {
					t.Errorf("complete page lacks %q", heading)
				}
			}
			for _, name := range map[string][]string{
				"generate":         {"--output-compression", "--partial-images", "--moderation"},
				"edit":             {"--mask", "--input-fidelity", "--output-compression"},
				"create-variation": {"--image", "--response-format", "--output-dir"},
				"preview":          {"--inline"},
			}[operation] {
				if !strings.Contains(got.stdout, name) {
					t.Errorf("complete help omitted %q", name)
				}
			}
			exampleOperation := operation
			if operation == "create-variation" {
				exampleOperation = "edit"
			}
			_, examples, _ := strings.Cut(got.stdout, "EXAMPLES\n")
			examples, _, _ = strings.Cut(examples, "\nFLAGS")
			wantExamples := 1
			if operation == "edit" {
				wantExamples = 2
				for _, line := range []string{
					`openai images edit --image "photo.png" --prompt "Make the sky purple" --name purple-sky`,
					`openai images edit --reference file-demo --prompt "Make the sky purple"`,
				} {
					if !strings.Contains(examples, line) {
						t.Errorf("missing complete edit example %q: %s", line, examples)
					}
				}
			}
			if strings.Count(examples, "openai images "+exampleOperation+" ") != wantExamples {
				t.Errorf("expected %d complete examples: %s", wantExamples, examples)
			}
			if strings.Contains(got.stdout, "Full help:") || strings.Contains(got.stdout, "help --all") {
				t.Errorf("complete help advertises a second help mode: %s", got.stdout)
			}
		})
	}
}

func TestMainVariationHelpRetirementGuidance(t *testing.T) {
	for _, args := range [][]string{
		{"openai", "images", "create-variation", "--help"},
		{"openai", "help", "images", "create-variation"},
		{"openai", "images", "help", "create-variation"},
		{"openai", "help", "--all", "images", "create-variation"},
		{"openai", "help", "images", "create-variation", "--all"},
		{"openai", "images", "help", "--all", "create-variation"},
	} {
		t.Run(strings.Join(args[1:], "/"), func(t *testing.T) {
			result := runMainDispatchWithEnv(t, "bash",
				[]string{"OPENAI_BASE_URL=not a URL", "OPENAI_API_KEY="}, args...)
			if result.code != 0 || result.stderr != "" {
				t.Fatalf("variation help must not attempt a request: %+v", result)
			}
			text := strings.Join(strings.Fields(result.stdout), " ")
			for _, want := range []string{
				"retired and no longer available",
				`openai images edit --image "photo.png" --prompt "Create a variation of this image"`,
			} {
				if !strings.Contains(text, want) {
					t.Errorf("variation help missing %q:\n%s", want, result.stdout)
				}
			}
			for _, stale := range []string{
				"images create-variation --image",
				"Supports dall-e-2 only",
				"Saving default when model and response-format are omitted",
				"CLI saving requests b64_json for DALL-E",
			} {
				if strings.Contains(text, stale) {
					t.Errorf("variation help still advertises %q:\n%s", stale, result.stdout)
				}
			}
		})
	}
}

func TestMainHelpImagePicker(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"openai", "images", "generate", "--help"}, []string{"Run without flags to open the image picker.", "--format json without --name or --output-dir"}},
		{[]string{"openai", "help", "--all", "images", "generate"}, []string{"Run without flags to choose settings", "the picker reopens with your settings", "Ctrl+C exits."}},
	} {
		got := runMainDispatch(t, "bash", tc.args...)
		if got.code != 0 || got.stderr != "" {
			t.Fatalf("picker help failed: %+v", got)
		}
		text := strings.Join(strings.Fields(got.stdout), " ")
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Errorf("missing picker guidance %q: %s", want, text)
			}
		}
		if strings.Contains(got.stdout, "\x1b") {
			t.Fatalf("help should stay plain: %q", got.stdout)
		}
	}
}
