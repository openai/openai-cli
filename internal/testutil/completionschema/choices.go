package completionschema

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/requestflag"
)

// This test projects suggested literals, not every value a JSON Schema accepts.
// In particular an open string remains open even when another union arm lists familiar values.
type choices struct {
	closed     bool
	values     []string
	deprecated []string // Accepted by the schema, omitted from suggestions.
	file       bool
}

func (c *choices) merge(other choices) {
	c.closed = c.closed && other.closed
	c.values = append(c.values, other.values...)
	c.deprecated = append(c.deprecated, other.deprecated...)
	c.file = c.file || other.file
}

// Restrictive schema keywords apply to visible and deprecated choices alike.
func (c *choices) retain(allowed func(string) (bool, error)) error {
	for _, list := range []*[]string{&c.values, &c.deprecated} {
		filtered := (*list)[:0]
		for _, raw := range *list {
			ok, err := allowed(raw)
			if err != nil {
				return err
			}
			if ok {
				filtered = append(filtered, raw)
			}
		}
		*list = filtered
	}
	return nil
}

// Repeated occurrences inside one branch still count as one matching branch.
func (c choices) checkExclusive(seen map[string]int, branch int) error {
	for _, list := range [][]string{c.values, c.deprecated} {
		for _, raw := range list {
			key, err := requestflag.CompletionLiteralKey(raw)
			if err != nil {
				return err
			}
			if previous, found := seen[key]; found && previous != branch {
				return fmt.Errorf("cannot assert exclusive choices for overlapping oneOf branches")
			}
			seen[key] = branch
		}
	}
	return nil
}

// A repeated flag appends one element. Whole-container constraints cannot
// become operand choices. Ordinary arrays still get their choices from items.
func checkRepeatedArray(schema map[string]any) error {
	for _, key := range []string{"enum", "const"} {
		if _, found := schema[key]; found {
			return fmt.Errorf("cannot project whole-array %s onto a repeated flag operand", key)
		}
	}
	for _, key := range []string{"additionalItems", "unevaluatedItems"} {
		if _, found := schema[key]; found {
			return fmt.Errorf("cannot verify %s for a repeated flag", key)
		}
	}
	if !usesItemChoices(schema) {
		for _, key := range []string{"items", "minItems", "maxItems", "uniqueItems"} {
			if _, found := schema[key]; found {
				return fmt.Errorf("cannot verify %s alongside a repeated array reference or composition", key)
			}
		}
	}
	if unique, found := schema["uniqueItems"]; found && unique != false {
		return fmt.Errorf("cannot verify uniqueItems for a repeated flag")
	}
	minimum, maximum := 0, -1
	for _, key := range []string{"minItems", "maxItems"} {
		raw, found := schema[key]
		if !found {
			continue
		}
		count, ok := raw.(int)
		if !ok || count < 0 {
			return fmt.Errorf("invalid %s: %v", key, raw)
		}
		if key == "minItems" {
			minimum = count
		} else {
			maximum = count
		}
	}
	if maximum == 0 || maximum >= 0 && minimum > maximum {
		return fmt.Errorf("no repeated operand fits minItems %d and maxItems %d", minimum, maximum)
	}
	return nil
}

func readAt(doc map[string]any, ref string, repeated bool, active map[string]bool) (choices, error) {
	if !strings.HasPrefix(ref, "#/") {
		return choices{}, fmt.Errorf("expected local schema pointer: %s", ref)
	}
	if active[ref] {
		return choices{}, fmt.Errorf("cyclic completion schema: %s", ref)
	}
	active[ref] = true
	defer delete(active, ref)
	var node any = doc
	for _, part := range strings.Split(ref[2:], "/") {
		key := strings.NewReplacer("~1", "/", "~0", "~").Replace(part)
		switch x := node.(type) {
		case map[string]any:
			node = x[key]
		case []any:
			i, e := strconv.Atoi(key)
			if e != nil || i < 0 || i >= len(x) {
				return choices{}, fmt.Errorf("invalid index in %s", ref)
			}
			node = x[i]
		default:
			return choices{}, fmt.Errorf("invalid schema pointer %s", ref)
		}
	}
	schema, ok := node.(map[string]any)
	if !ok {
		return choices{}, fmt.Errorf("%s does not reference a schema", ref)
	}
	return evaluate(doc, schema, repeated, active)
}

func evaluate(doc, s map[string]any, repeated bool, active map[string]bool) (choices, error) {
	var out choices
	if repeated {
		if err := checkRepeatedArray(s); err != nil {
			return out, err
		}
	}
	// These keywords change membership. Refuse unimplemented forms rather than silently
	// treating conditional choices as unconditional shell suggestions.
	for _, key := range []string{"if", "then", "else", "not", "dependentSchemas", "prefixItems", "contains"} {
		if _, ok := s[key]; ok {
			return out, fmt.Errorf("unsupported completion schema keyword %s", key)
		}
	}
	compositions := 0
	for _, key := range []string{"$ref", "allOf", "anyOf", "oneOf"} {
		if _, exists := s[key]; exists {
			compositions++
		}
	}
	if compositions > 1 {
		return out, fmt.Errorf("cannot combine multiple schema composition keywords")
	}
	switch {
	case s["$ref"] != nil:
		ref, ok := s["$ref"].(string)
		if !ok {
			return out, fmt.Errorf("invalid $ref")
		}
		part, err := readAt(doc, ref, repeated, active)
		if err != nil {
			return out, err
		}
		out = part
	case s["allOf"] != nil:
		// Castiron represents legacy nullable references as allOf: [schema,{nullable:true}].
		// A second constraining branch is an intersection, not another list of suggestions.
		parts, ok := s["allOf"].([]any)
		if !ok || len(parts) == 0 {
			return out, fmt.Errorf("invalid allOf")
		}
		defined, nullable, bareRef := false, false, false
		for _, branch := range parts {
			b, ok := branch.(map[string]any)
			if !ok {
				return out, fmt.Errorf("invalid allOf branch")
			}
			if len(b) == 1 && b["nullable"] == true {
				nullable = true
				continue
			}
			if defined {
				return out, fmt.Errorf("unsupported intersection of completion schemas")
			}
			_, bareRef = b["$ref"].(string)
			bareRef = bareRef && len(b) == 1
			var err error
			out, err = evaluate(doc, b, repeated, active)
			if err != nil {
				return out, err
			}
			defined = true
		}
		if nullable {
			if len(parts) != 2 || !bareRef {
				return out, fmt.Errorf("nullable allOf requires one bare reference and one nullable modifier")
			}
			if !repeated {
				out.values = append(out.values, "null")
			}
		}
		if !defined {
			return out, fmt.Errorf("allOf has no constraining branch")
		}
	case s["anyOf"] != nil || s["oneOf"] != nil:
		key := "anyOf"
		if s["oneOf"] != nil {
			key = "oneOf"
		}
		branches, ok := s[key].([]any)
		if !ok || len(branches) == 0 {
			return out, fmt.Errorf("invalid %s", key)
		}
		out.closed = true
		allFile := true
		seen := map[string]int{}
		for index, branch := range branches {
			b, ok := branch.(map[string]any)
			if !ok {
				return out, fmt.Errorf("invalid %s branch", key)
			}
			if repeated && b["type"] == "null" {
				continue
			} // Null container has no repeatable element.
			child, err := evaluate(doc, b, repeated, active)
			if err != nil {
				return out, err
			}
			if key == "oneOf" {
				if err := child.checkExclusive(seen, index); err != nil {
					return out, err
				}
			}
			allFile = allFile && child.file
			out.merge(child)
		}
		out.file = allFile
		if key == "oneOf" && !out.closed && len(seen) > 0 {
			return out, fmt.Errorf("cannot establish exclusive choices for open oneOf branches")
		}
	default:
		types := []any{s["type"]}
		if many, ok := s["type"].([]any); ok {
			types = many
		}
		var literals []any
		if enum, ok := s["enum"].([]any); ok {
			literals = enum
			out.closed = true
		} else if v, ok := s["const"]; ok {
			literals = []any{v}
			out.closed = true
		} else {
			out.closed = true
			for _, typ := range types {
				switch typ {
				case "null":
					if !repeated {
						out.values = append(out.values, "null")
					}
				case "boolean":
					out.values = append(out.values, "true", "false")
				case "array":
					items, ok := s["items"].(map[string]any)
					if !ok {
						return out, fmt.Errorf("array completion has no items schema")
					}
					part, err := evaluate(doc, items, false, active)
					if err != nil {
						return out, err
					}
					if repeated {
						out.merge(part)
					} else {
						// A flag accepting an entire array can suggest valid singleton examples.
						out.closed = false
						for _, v := range part.values {
							out.values = append(out.values, "["+v+"]")
						}
						for _, v := range part.deprecated {
							out.deprecated = append(out.deprecated, "["+v+"]")
						}
					}
				default:
					out.closed = false
				}
			}
		}
		for _, lit := range literals {
			value, err := json.Marshal(lit)
			if err != nil {
				return out, err
			}
			out.values = append(out.values, string(value))
		}
		out.file = out.file || s["format"] == "binary"
	}
	// A restrictive sibling applies in addition to a reference or combinator.
	// Do not turn a narrow enum back into every choice from the referenced type.
	composite := s["$ref"] != nil || s["anyOf"] != nil || s["oneOf"] != nil || s["allOf"] != nil
	_, hasConst := s["const"]
	if composite && (s["enum"] != nil || hasConst) || !composite && s["enum"] != nil && hasConst {
		if !out.closed || repeated || s["nullable"] == true {
			return out, fmt.Errorf("cannot intersect an open, repeated or nullable suggestion domain with sibling enum/const")
		}
		intersect := func(literals []any) error {
			allowed := map[string]bool{}
			for _, v := range literals {
				switch v.(type) {
				case []any, map[string]any:
					return fmt.Errorf("non-scalar literal in sibling enum/const")
				}
				raw, err := json.Marshal(v)
				if err != nil {
					return err
				}
				key, err := requestflag.CompletionLiteralKey(string(raw))
				if err != nil {
					return err
				}
				allowed[key] = true
			}
			return out.retain(func(raw string) (bool, error) {
				key, err := requestflag.CompletionLiteralKey(raw)
				return allowed[key], err
			})
		}
		if raw, ok := s["enum"]; ok {
			literals, ok := raw.([]any)
			if !ok || len(literals) == 0 {
				return out, fmt.Errorf("expected a nonempty sibling enum")
			}
			if err := intersect(literals); err != nil {
				return out, err
			}
		}
		if hasConst {
			if err := intersect([]any{s["const"]}); err != nil {
				return out, err
			}
		}
		if len(out.values) == 0 && len(out.deprecated) == 0 {
			return out, fmt.Errorf("sibling enum/const has no choices in the referenced domain")
		}
	}
	if !repeated && s["nullable"] == true {
		out.values = append(out.values, "null")
	}
	// Restrictive siblings also apply to choices inherited from a reference or union.
	if err := out.retain(func(raw string) (bool, error) { return permitsValue(s, raw, repeated) }); err != nil {
		return out, err
	}
	if retired, ok := s["x-openai-enum-deprecations"].(map[string]any); ok {
		out.values = slices.DeleteFunc(out.values, func(raw string) bool {
			var text string
			if !strings.HasPrefix(raw, `"`) || json.Unmarshal([]byte(raw), &text) != nil {
				return false
			}
			if _, deprecated := retired[text]; deprecated {
				out.deprecated = append(out.deprecated, raw)
				return true
			}
			return false
		})
	}
	return out, nil
}

// permitsValue checks the JSON type and size of each proposed operand.
// Fail explicitly when the test cannot verify a restriction on its value type.
func permitsValue(schema map[string]any, raw string, repeated bool) (bool, error) {
	var value any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return false, err
	}
	// A repeatable array flag takes one element. Its items schema was checked
	// when evaluate visited the child. The container type describes the request.
	types := []any{schema["type"]}
	if many, ok := schema["type"].([]any); ok {
		types = many
	}
	if repeated && slices.Contains(types, any("array")) {
		for _, t := range types {
			if t != "array" && t != "null" {
				return false, fmt.Errorf("cannot identify the array operand in type %v", types)
			}
		}
		return true, nil
	}
	if typ := schema["type"]; typ != nil && !(value == nil && schema["nullable"] == true) {
		if !slices.ContainsFunc(types, func(t any) bool { return matchesType(t, value) }) {
			return false, nil
		}
	}
	var unsupported []string
	var size int
	var minKey, maxKey string
	switch v := value.(type) {
	case string:
		size, minKey, maxKey = utf8.RuneCountInString(v), "minLength", "maxLength"
		unsupported = []string{"pattern"}
	case json.Number:
		unsupported = []string{"minimum", "maximum", "exclusiveMinimum", "exclusiveMaximum", "multipleOf"}
	case []any:
		size, minKey, maxKey = len(v), "minItems", "maxItems"
		unsupported = []string{"uniqueItems", "additionalItems", "unevaluatedItems"}
		if !usesItemChoices(schema) {
			unsupported = append(unsupported, "items")
		}
	case map[string]any:
		size, minKey, maxKey = len(v), "minProperties", "maxProperties"
		unsupported = []string{"properties", "required", "additionalProperties", "patternProperties", "propertyNames", "dependentRequired", "dependencies", "unevaluatedProperties"}
	}
	if minKey != "" {
		for _, key := range []string{minKey, maxKey} {
			if bound, exists := schema[key]; exists {
				n, ok := bound.(int)
				if !ok || n < 0 {
					return false, fmt.Errorf("invalid %s: %v", key, bound)
				}
				if key == minKey && size < n || key == maxKey && size > n {
					return false, nil
				}
			}
		}
	}
	for _, key := range unsupported {
		if _, exists := schema[key]; exists {
			return false, fmt.Errorf("cannot verify %s for completion value %s", key, raw)
		}
	}
	return true, nil
}

// For a plain array the choices come from its items. A literal from an enum,
// const, or composed schema must independently satisfy any sibling items rule.
func usesItemChoices(schema map[string]any) bool {
	for _, key := range []string{"enum", "const", "$ref", "allOf", "anyOf", "oneOf"} {
		if _, exists := schema[key]; exists {
			return false
		}
	}
	return true
}

func matchesType(typ, value any) bool {
	switch typ {
	case "string":
		_, ok := value.(string)
		return ok
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "null":
		return value == nil
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		n, ok := value.(json.Number)
		return ok && requestflag.CompletionNumberIsInteger(n)
	default:
		return false
	}
}
