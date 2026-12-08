// Package completionschema checks generated CLI flags against the retained OpenAPI input.
// Generated test rows contain source addresses, never expected suggestions.
package completionschema

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
	"go.yaml.in/yaml/v3"
)

// Source links one flag declaration to its exact schema location. Non-request
// controls such as pagination and binary output use their generator-defined kind.
type Source struct {
	Command  *cli.Command
	Flag     string
	Pointers []string
	Kind     string
}

type declaration interface {
	cli.Flag
	CompletionDeclaration() (requestflag.CompletionSpec, bool)
	ValidateCompletion() error
}

func Check(t *testing.T, root *cli.Command, sources []Source) {
	t.Helper()
	data, err := os.ReadFile("../../api_reference/openapi.transformed.yml")
	if err != nil {
		t.Fatal(err)
	}
	document, err := decodeSchema(data)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range verify(document, root, sources) {
		t.Error(err)
	}
}

func decodeSchema(data []byte) (map[string]any, error) {
	var tree yaml.Node
	if err := yaml.Unmarshal(data, &tree); err != nil {
		return nil, err
	}
	var prepareScalars func(*yaml.Node)
	prepareScalars = func(n *yaml.Node) {
		if n.Tag == "!!timestamp" {
			// OpenAPI is JSON-shaped. Keep date-like model IDs as strings.
			n.Tag = "!!str"
		} else if n.Tag == "!!float" && n.Style&yaml.TaggedStyle != 0 {
			if _, ok := overflowingSchemaDecimal(n.Value); ok {
				// yaml.v3 rejects explicit floats outside float64. Restore them like plain decimals below.
				n.Tag, n.Style = "!!str", 0
			}
		}
		for _, child := range n.Content {
			prepareScalars(child)
		}
	}
	prepareScalars(&tree)
	var document map[string]any
	if err := tree.Decode(&document); err != nil {
		return nil, err
	}
	if len(tree.Content) > 0 {
		if _, err := restoreSchemaDecimals(tree.Content[0], document); err != nil {
			return nil, err
		}
	}
	return document, nil
}

// yaml.v3 decodes decimals as float64. Use the source spelling so distinct schema choices stay distinct.
func restoreSchemaDecimals(node *yaml.Node, value any) (any, error) {
	if node.Kind == yaml.AliasNode {
		return restoreSchemaDecimals(node.Alias, value)
	}
	switch values := value.(type) {
	case float64:
		return schemaDecimal(node.Value), nil
	case string:
		// yaml.v3 resolves overflowing plain decimals as strings. Quoting or an explicit tag preserves string intent.
		if node.Style == 0 {
			if number, ok := overflowingSchemaDecimal(values); ok {
				return number, nil
			}
		}
	case []any:
		for i, item := range values {
			restored, err := restoreSchemaDecimals(node.Content[i], item)
			if err != nil {
				return nil, err
			}
			values[i] = restored
		}
	case map[string]any:
		// Let yaml.v3 resolve merged mapping keys before matching their original scalar nodes.
		var fields map[string]yaml.Node
		if err := node.Decode(&fields); err != nil {
			return nil, err
		}
		for key, field := range fields {
			restored, err := restoreSchemaDecimals(&field, values[key])
			if err != nil {
				return nil, err
			}
			values[key] = restored
		}
	}
	return value, nil
}

func overflowingSchemaDecimal(raw string) (json.Number, bool) {
	if len(raw) == 0 || !strings.ContainsRune("+-0123456789.", rune(raw[0])) {
		return "", false
	}
	number := schemaDecimal(raw)
	_, err := strconv.ParseFloat(string(number), 64)
	return number, errors.Is(err, strconv.ErrRange) && json.Valid([]byte(number))
}

// Convert YAML decimal punctuation without converting through float64. JSON encoding rejects nonfinite or unsupported spellings.
func schemaDecimal(raw string) json.Number {
	raw = strings.TrimPrefix(strings.ReplaceAll(raw, "_", ""), "+")
	mantissa, exponent, hasExponent := strings.Cut(strings.ToLower(raw), "e")
	sign := ""
	if strings.HasPrefix(mantissa, "-") {
		sign, mantissa = "-", mantissa[1:]
	}
	whole, fraction, hasPoint := strings.Cut(mantissa, ".")
	if whole == "" && fraction == "" {
		return json.Number(raw)
	}
	whole = strings.TrimLeft(whole, "0")
	if whole == "" {
		whole = "0"
	}
	number := sign + whole
	if hasPoint && fraction != "" {
		number += "." + fraction
	}
	if hasExponent {
		number += "e" + exponent
	}
	return json.Number(number)
}

type key struct {
	cmd  *cli.Command
	flag string
}

func verify(doc map[string]any, root *cli.Command, sources []Source) []error {
	var failures []error
	remaining := map[key]declaration{}
	paths := map[*cli.Command]string{}
	var walk func(*cli.Command, string)
	walk = func(c *cli.Command, parent string) {
		if _, seen := paths[c]; c == nil || seen {
			return
		}
		paths[c] = strings.TrimSpace(parent + " " + c.Name)
		for _, f := range c.Flags {
			if d, ok := f.(declaration); ok {
				k := key{c, f.Names()[0]}
				if remaining[k] != nil {
					failures = append(failures, fmt.Errorf("%s --%s: duplicate declaration", paths[c], k.flag))
				}
				remaining[k] = d
			}
		}
		for _, child := range c.Commands {
			walk(child, paths[c])
		}
	}
	walk(root, "")
	if len(remaining) == 0 {
		return []error{fmt.Errorf("empty generated command tree")}
	}
	for _, row := range sources {
		k := key{row.Command, row.Flag}
		flag := remaining[k]
		if flag == nil {
			failures = append(failures, fmt.Errorf("--%s: duplicate or unregistered source", row.Flag))
			continue
		}
		delete(remaining, k)
		if row.Kind == "client-option" && row.Command != root {
			failures = append(failures, fmt.Errorf("%s --%s: client option outside root", row.Command.Name, row.Flag))
			continue
		}
		if err := compare(doc, flag, row); err != nil {
			failures = append(failures, fmt.Errorf("%s --%s: %w", paths[row.Command], row.Flag, err))
		}
	}
	for k := range remaining {
		failures = append(failures, fmt.Errorf("%s --%s: missing schema source", paths[k.cmd], k.flag))
	}
	return failures
}

func compare(doc map[string]any, flag declaration, row Source) error {
	if err := flag.ValidateCompletion(); err != nil {
		return err
	}
	spec, repeated := flag.CompletionDeclaration()
	want := choices{closed: false}
	path := requestflag.CompletionPathNone
	if row.Kind != "" {
		if inner, ok := flag.(requestflag.HasOuterFlag); ok && inner.GetOuterFlag() != nil {
			return fmt.Errorf("inner request field labeled %s", row.Kind)
		}
		if wire, ok := flag.(requestflag.InRequest); ok && row.Kind != "stream-control" &&
			(wire.IsBodyRoot() || wire.GetBodyPath() != "" || wire.GetPathParam() != "" || wire.GetQueryPath() != "" || wire.GetHeaderPath() != "") {
			return fmt.Errorf("bound request field labeled %s", row.Kind)
		}
		if len(row.Pointers) > 0 {
			return fmt.Errorf("control has request-schema pointers")
		}
		switch row.Kind {
		case "binary-output":
			path = requestflag.CompletionPathFileOrStdout
		case "pagination-control", "client-option":
		case "stream-control":
			want = choices{closed: true, values: []string{"true", "false"}}
		default:
			return fmt.Errorf("unrecognized control kind %q", row.Kind)
		}
		if row.Kind == "pagination-control" && row.Flag != "max-items" || row.Kind == "binary-output" && row.Flag != "output" || row.Kind == "stream-control" && row.Flag != "stream" {
			return fmt.Errorf("unexpected %s control", row.Kind)
		}
	} else {
		if len(row.Pointers) == 0 {
			return fmt.Errorf("request flag has no schema pointer")
		}
		want.closed = true
		for _, ref := range row.Pointers {
			choice, err := readAt(doc, ref, repeated, map[string]bool{})
			if err != nil {
				return err
			}
			want.merge(choice)
		}
		if want.file {
			path = requestflag.CompletionPathFile
		}
	}
	if spec.Path != path {
		return fmt.Errorf("path rule %v, want %v", spec.Path, path)
	}
	domain := requestflag.CompletionOpen
	if want.closed {
		domain = requestflag.CompletionClosed
	}
	if spec.Domain != domain {
		return fmt.Errorf("domain %v, want %v (%v)", spec.Domain, domain, row.Pointers)
	}
	values, err := sortedLiteralKeys(spec.Values)
	if err != nil {
		return err
	}
	schemaValues, err := sortedLiteralKeys(want.values)
	if err != nil {
		return err
	}
	// Several schema sources can contribute the same suggestion. A flag should declare it once.
	want.values = slices.Compact(schemaValues)
	if !slices.Equal(values, want.values) {
		return fmt.Errorf("suggestions %v, schema %v (%v)", values, want.values, row.Pointers)
	}
	return nil
}

func sortedLiteralKeys(literals []string) ([]string, error) {
	keys := make([]string, 0, len(literals))
	for _, literal := range literals {
		key, err := requestflag.CompletionLiteralKey(literal)
		if err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys, nil
}
