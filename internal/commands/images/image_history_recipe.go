package images

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/readable"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
	"github.com/tidwall/gjson"
)

// The generated snippets carry request data only. The language's SDK resolves
// credentials and connection settings at execution time.
func writeHistoryRecipe(out io.Writer, entry imageHistoryEntry, language string) error {
	body, err := json.MarshalIndent(entry.Request, "", "  ")
	if err != nil {
		return err
	}
	edit := entry.Operation != "generate"
	method, route := "generate", "generations"
	if edit {
		method, route = "edit", "edits"
	}
	if entry.Operation == "create-variation" {
		method, route = "createVariation", "variations"
	}
	switch language {
	case "", "json":
		_, err = fmt.Fprintln(out, string(body))
	case "python":
		call := method
		if call == "createVariation" {
			call = "create_variation"
		}
		var b strings.Builder
		b.WriteString("import json\nimport os\nfrom contextlib import ExitStack\nfrom openai import OpenAI\n\n")
		b.WriteString("base_url = os.getenv('OPENAI_BASE_URL')\n")
		b.WriteString("client = OpenAI(base_url=base_url.split('?', 1)[0].split('#', 1)[0]) if base_url else OpenAI()\n")
		fmt.Fprintf(&b, "request = json.loads(%s)\n", strconv.QuoteToASCII(string(body)))
		if edit {
			b.WriteString("with ExitStack() as files:\n    sources = [files.enter_context(open(p, 'rb')) for p in request['image']]\n")
			if method == "createVariation" {
				b.WriteString("    request['image'] = sources[0]\n")
			} else {
				b.WriteString("    request['image'] = sources\n")
			}
			b.WriteString("    for field in ('mask', 'markup'):\n        if field in request:\n            request[field] = files.enter_context(open(request[field], 'rb'))\n    ")
		}
		fmt.Fprintf(&b, "result = client.images.%s(**request)\n", call)
		_, err = io.WriteString(out, b.String())
	case "node":
		var b strings.Builder
		b.WriteString("import OpenAI from 'openai';\n")
		if edit {
			b.WriteString("import { createReadStream } from 'node:fs';\n")
		}
		b.WriteString("\nconst baseURL = process.env.OPENAI_BASE_URL;\n")
		b.WriteString("const client = baseURL ? new OpenAI({ baseURL: baseURL.split(/[?#]/, 1)[0] }) : new OpenAI();\n")
		fmt.Fprintf(&b, "const request = %s;\n", readable.Text(string(body)))
		if edit {
			if method == "createVariation" {
				b.WriteString("request.image = createReadStream(request.image[0]);\n")
			} else {
				b.WriteString("request.image = request.image.map(path => createReadStream(path));\n")
			}
			b.WriteString("for (const field of ['mask', 'markup']) {\n  if (request[field]) request[field] = createReadStream(request[field]);\n}\n")
		}
		fmt.Fprintf(&b, "const result = await client.images.%s(request);\n", method)
		_, err = io.WriteString(out, b.String())
	case "curl":
		words := []string{
			"curl", "--globoff", "--fail-with-body", "-X", "POST", `"${base_url%/}/images/` + route + `"`,
			"-H", `"Authorization: Bearer ${OPENAI_API_KEY}"`,
			"-H", `"${OPENAI_PROJECT_ID:+OpenAI-Project: $OPENAI_PROJECT_ID}"`,
			"-H", `"${OPENAI_ORG_ID:+OpenAI-Organization: $OPENAI_ORG_ID}"`,
		}
		type curlField struct{ flag, value string }
		var fields []curlField
		if edit {
			keys := make([]string, 0, len(entry.Request))
			for k := range entry.Request {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, key := range keys {
				switch key {
				case "image", "mask", "markup":
					var paths []string
					if key == "image" {
						if err := json.Unmarshal(entry.Request[key], &paths); err != nil {
							return err
						}
					} else {
						paths = []string{imageHistoryString(entry.Request, key)}
					}
					field := key
					if key == "image" && method != "createVariation" {
						field = "image[]"
					}
					for _, p := range paths {
						escaped := strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(p)
						fields = append(fields, curlField{"-F", field + "=@\"" + escaped + "\""})
					}
				case "svg":
					svg := gjson.ParseBytes(entry.Request[key])
					if model := svg.Get("model"); model.Type == gjson.String {
						fields = append(fields, curlField{"--form-string", "svg[model]=" + model.String()})
					}
					if effort := svg.Get("reasoning.effort"); effort.Type == gjson.String || effort.Raw == "null" {
						fields = append(fields, curlField{"--form-string", "svg[reasoning][effort]=" + effort.String()})
					}
				default:
					fields = append(fields, curlField{"--form-string", key + "=" + imageHistoryString(entry.Request, key)})
				}
			}
		} else {
			words = append(words, "-H", "'Content-Type: application/json'")
			fields = append(fields, curlField{"--data-binary", readable.Text(string(body))})
		}
		for _, field := range fields {
			if strings.IndexByte(field.value, 0) >= 0 {
				return imageSavingFailure("Use the Python or Node.js recipe for form values containing NUL.", nil)
			}
			words = append(words, field.flag, quoteHistoryCurlArgument(field.value))
		}
		// A relative endpoint replaces the base query and fragment. The subshell
		// keeps the temporary variable local and returns curl's exit status.
		const setup = `(
  base_url=${OPENAI_BASE_URL:-https://api.openai.com/v1}
  base_url=${base_url%%[?#]*}
  `
		_, err = fmt.Fprintln(out, setup+strings.Join(words, " ")+"\n)")
	default:
		return errors.New("choose json, curl, python or node")
	}
	return err
}

// POSIX quotes preserve newlines. Other controls use one printf per argument.
func quoteHistoryCurlArgument(value string) string {
	if _, control := cliterminal.QuoteProperties(strings.ReplaceAll(value, "\n", "")); !control {
		return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'"
	}
	// Command substitution strips trailing newlines, so quote those separately.
	prefix := strings.TrimRight(value, "\n")
	var b strings.Builder
	b.WriteString(`"$(printf '`)
	for i := range len(prefix) {
		fmt.Fprintf(&b, "\\%03o", prefix[i])
	}
	b.WriteString(`')"`)
	if trailing := len(value) - len(prefix); trailing > 0 {
		b.WriteByte('\'')
		b.WriteString(strings.Repeat("\n", trailing))
		b.WriteByte('\'')
	}
	return b.String()
}
