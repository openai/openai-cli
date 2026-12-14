package schema

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/requestflag"
)

// This is a conservative inline subset, not a general JSON Schema compiler.
// No keyword dispatches to a URI resolver, filesystem or regular expression engine.
func checkSchema(ctx context.Context, data []byte) error {
	if len(data) > maxSchemaBytes {
		return problem("The schema exceeds 256 KiB. Simplify the schema.")
	}
	root, err := jsonObject(ctx, data)
	if err != nil {
		return err
	}
	check := checker{ctx: ctx}
	return check.node(root, "root", 1)
}

func jsonObject(ctx context.Context, data []byte) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Restrict the shared duplicate-key decoder to its JSON branch. Never
	// interpret an invalid document as YAML or expand request file arguments.
	if !utf8.Valid(data) {
		return nil, problem("Save the document as UTF-8 JSON.")
	}
	if !json.Valid(data) {
		return nil, problem("Use one UTF-8 JSON object. Remove Markdown, comments and trailing data.")
	}
	if !boundedJSON(data) {
		return nil, problem("Use valid Unicode escapes and at most 48 nested JSON containers.")
	}
	if !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, problem("Use a JSON object at the root.")
	}
	object, err := requestflag.UnmarshalRequestObjectContext(ctx, data)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, problem("Use unique keys in every JSON object. Check duplicate names and escaped spellings.")
	}
	return object, nil
}

// Input already passed json.Valid. Bound decoder recursion and reject lone
// UTF-16 surrogates before decoding can silently replace them with U+FFFD.
func boundedJSON(data []byte) bool {
	depth, quoted := 0, false
	for i := 0; i < len(data); i++ {
		switch data[i] {
		case '"':
			quoted = !quoted
		case '{', '[':
			if !quoted {
				depth++
				if depth > 48 {
					return false
				}
			}
		case '}', ']':
			if !quoted {
				depth--
			}
		case '\\':
			i++
			if data[i] != 'u' {
				continue
			}
			code, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
			i += 4
			if code < 0xd800 || code > 0xdfff {
				continue
			}
			if code >= 0xdc00 || i+6 >= len(data) || string(data[i+1:i+3]) != `\u` {
				return false
			}
			low, _ := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}

type checker struct {
	ctx                                context.Context
	properties, enumValues, characters int
}

// Locate properties by their position in required. Names, annotations and
// arbitrary keywords can carry private input and never enter diagnostics.
func (c *checker) node(value any, at string, depth int) error {
	if err := c.ctx.Err(); err != nil {
		return err
	}
	if depth > 10 {
		return problem(at + " exceeds the local limit of 10 schema levels. Reduce nesting.")
	}
	node, ok := value.(map[string]any)
	if !ok {
		return problem(at + " must be an inline schema object.")
	}
	if depth == 1 && node["type"] != "object" {
		return problem("Use type object at the root. Put alternatives inside a property.")
	}
	kind, nullable := schemaType(node["type"])
	if _, union := node["anyOf"]; union {
		if depth == 1 {
			return problem("Move anyOf inside a property. The root must be an object.")
		}
		kind = "anyOf"
	}
	keys := make([]string, 0, len(node))
	for key := range node {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		field := node[key]
		switch key {
		case "title", "description":
			if _, ok := field.(string); !ok {
				return problem(at + " needs a string for " + key + ".")
			}
		case "type":
			if kind == "anyOf" {
				return problem(at + " must put type inside each anyOf alternative.")
			}
		case "properties", "required", "additionalProperties":
			if kind != "object" {
				return problem(at + " can use " + key + " only with type object.")
			}
		case "items":
			if kind != "array" {
				return problem(at + " can use items only with type array.")
			}
		case "enum":
			if kind != "string" {
				return problem(at + " can use enum only with a string type in this checker.")
			}
		case "anyOf":
		case "$ref", "$dynamicRef", "$recursiveRef", "$defs", "definitions", "$id", "$schema":
			return problem(at + " uses " + key + ". Inline schemas only. Remove references and schema identifiers.")
		default:
			return problem(at + " contains an unsupported keyword. Use the inline subset described in schema check help.")
		}
	}
	switch kind {
	case "object":
		return c.object(node, at, depth)
	case "array":
		return c.node(node["items"], at+".items", depth+1)
	case "anyOf":
		alternatives, _ := node["anyOf"].([]any)
		if len(alternatives) == 0 {
			return problem(at + ".anyOf needs a nonempty array of inline schemas.")
		}
		for i, alternative := range alternatives {
			if err := c.node(alternative, fmt.Sprintf("%s.anyOf[%d]", at, i), depth+1); err != nil {
				return err
			}
		}
	case "string":
		if values, ok := node["enum"]; ok {
			return c.enum(values, at, nullable)
		}
	case "number", "integer", "boolean":
	default:
		return problem(at + " needs a supported type. For a nullable field, pair one type with null in a type array.")
	}
	return nil
}

func schemaType(value any) (string, bool) {
	// Never interpret keyword names or malformed unions as a type.
	values, union := value.([]any)
	if union {
		if len(values) != 2 {
			return "", false
		}
		switch {
		case values[0] == "null":
			value = values[1]
		case values[1] == "null":
			value = values[0]
		default:
			return "", false
		}
	}
	kind, _ := value.(string)
	if kind == "anyOf" {
		return "", false
	}
	return kind, union
}

func (c *checker) object(node map[string]any, at string, depth int) error {
	if node["additionalProperties"] != false {
		return problem(at + " must explicitly set additionalProperties to false.")
	}
	properties, ok := node["properties"].(map[string]any)
	if !ok {
		return problem(at + " needs a properties object.")
	}
	c.properties += len(properties)
	if c.properties > 5000 {
		return problem("Reduce the schema to 5000 properties in total.")
	}
	required, ok := node["required"].([]any)
	if !ok || len(required) < len(properties) {
		return problem(at + " must list every property in required. This subset cannot omit keys. Use a nullable field only if a present key with null is acceptable.")
	}
	seen := make(map[string]bool, len(properties))
	for i, entry := range required {
		name, ok := entry.(string)
		child, found := properties[name]
		if !ok || !found || seen[name] {
			return problem(fmt.Sprintf("%s.required[%d] must name a declared property exactly once.", at, i))
		}
		seen[name] = true
		c.characters += utf8.RuneCountInString(name)
		if c.characters > 120000 {
			return problem("Reduce property names and enum strings to 120000 characters in total.")
		}
		if err := c.node(child, fmt.Sprintf("%s.property(required[%d])", at, i), depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (c *checker) enum(value any, at string, nullable bool) error {
	values, _ := value.([]any)
	c.enumValues += len(values)
	if c.enumValues > 1000 {
		return problem("Reduce the schema to 1000 enum values in total.")
	}
	seen := make(map[string]bool, len(values))
	null, chars := false, 0
	for _, value := range values {
		if value == nil && nullable && !null {
			null = true
			continue
		}
		s, ok := value.(string)
		if !ok || seen[s] {
			return problem(at + ".enum needs distinct strings. Only nullable enums can include null once.")
		}
		seen[s] = true
		chars += utf8.RuneCountInString(s)
	}
	if len(seen) == 0 || nullable != null {
		return problem(at + ".enum needs at least one string. Include JSON null explicitly if the enum should accept null.")
	}
	c.characters += chars
	if c.characters > 120000 || len(values) > 250 && chars > 15000 {
		return problem(at + ".enum exceeds the string budget. Use at most 15000 characters above 250 choices and 120000 across the schema.")
	}
	return nil
}
