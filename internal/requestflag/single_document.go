package requestflag

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// UnmarshalSingleDocument decodes piped input and structured operands without
// discarding extra YAML documents. Both permit scalars, arrays and empty input.
// Parser diagnostics must not expose input contents.
func UnmarshalSingleDocument(ctx context.Context, data []byte, v any) error {
	err := unmarshalRequiredDocument(ctx, data, v)
	if err == errEmptyDocument {
		return nil
	}
	return err
}

var errEmptyDocument = errors.New("expected a nonempty YAML document")

func unmarshalRequiredDocument(ctx context.Context, data []byte, v any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data = bytes.TrimPrefix(data, utf8BOM)
	// Valid JSON already contains exactly one value. Avoid building a YAML syntax
	// tree just to count documents for this common (potentially large) input.
	if json.Valid(data) {
		return unmarshalJSONNumbers(ctx, data, v)
	}
	return unmarshalSingleYAML(ctx, data, v)
}

func unmarshalSingleYAML(ctx context.Context, data []byte, v any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// The YAML lexer replaces malformed bytes with U+FFFD.
	if !utf8.Valid(data) {
		return errors.New("invalid UTF-8 in YAML input")
	}
	// Count syntax nodes because the YAML stream decoder skips empty documents.
	tokens := lexer.Tokenize(string(data))
	headers := 0
	for _, tk := range tokens {
		if err := ctx.Err(); err != nil {
			return err
		}
		if tk.Type == token.DocumentHeaderType {
			headers++
		}
	}
	// The parser stops at consecutive headers, hiding later documents when
	// the first is empty. Count header tokens too; quoted/block text is not
	// a document header.
	file, err := parser.Parse(tokens, 0)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || headers > 1 {
		return errors.New("expected a single YAML/JSON document")
	}
	documents := 0
	var body ast.Node
	for _, doc := range file.Docs {
		// The parser emits directives as separate entries. They are a
		// preamble, not a document; nil bodies still count as empty documents.
		if doc.Body != nil && doc.Body.Type() == ast.DirectiveType {
			continue
		}
		documents++
		body = doc.Body
	}
	if documents > 1 {
		return errors.New("expected a single YAML/JSON document")
	}
	if body == nil {
		return errEmptyDocument
	}
	// Decode the node we already validated. A second stream decoder would
	// buffer the same input and build another full syntax tree.
	return decodeYAMLNode(ctx, data, body, v)
}

func decodeYAMLNode(ctx context.Context, data []byte, body ast.Node, v any) error {
	if bytes.Contains(data, []byte("!!str")) {
		ast.Walk(yamlStringTags{}, body)
	}
	return yaml.NewDecoder(bytes.NewReader(nil)).DecodeFromNodeContext(ctx, body, v)
}

// go-yaml interprets a plain scalar before formatting it as !!str, so e.g.
// 00123 becomes 83. Restore its token text before the decoder resolves aliases.
type yamlStringTags struct{}

func (w yamlStringTags) Visit(node ast.Node) ast.Visitor {
	tag, ok := node.(*ast.TagNode)
	if !ok || tag.Directive != nil || token.ReservedTagKeyword(tag.Start.Value) != token.StringTag {
		return w
	}
	value := &tag.Value
	if anchor, ok := tag.Value.(*ast.AnchorNode); ok {
		value = &anchor.Value
	}
	switch (*value).(type) {
	case *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.InfinityNode, *ast.NanNode, *ast.NullNode:
		// A bare !!str has an implicit null token with no source text.
		if tk := (*value).GetToken(); tk.Type != token.ImplicitNullType {
			*value = ast.String(tk)
		}
	}
	return w
}
