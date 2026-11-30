package requestflag

import (
	"bytes"
	"encoding/json"
	"errors"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/lexer"
	"github.com/goccy/go-yaml/parser"
	"github.com/goccy/go-yaml/token"
)

// UnmarshalSingleDocument decodes implicit request input without discarding extra
// YAML documents. Unlike explicit request files, implicit input permits scalars,
// arrays, and empty input. Parser diagnostics must not expose input contents.
func UnmarshalSingleDocument(data []byte, v any) error {
	data = bytes.TrimPrefix(data, utf8BOM)
	// Valid JSON already contains exactly one value. Avoid building a YAML syntax
	// tree just to count documents for this common (potentially large) input.
	if !json.Valid(data) {
		// The YAML stream decoder skips empty documents, so count syntax nodes as
		// UnmarshalRequestObject does, including leading and trailing empty documents.
		tokens := lexer.Tokenize(string(data))
		headers := 0
		for _, tk := range tokens {
			if tk.Type == token.DocumentHeaderType {
				headers++
			}
		}
		// The parser stops at consecutive headers, hiding later documents when
		// the first is empty. Count header tokens too; quoted/block text is not
		// a document header.
		file, err := parser.Parse(tokens, 0)
		if err != nil || headers > 1 {
			return errors.New("expected a single YAML/JSON document")
		}
		documents := 0
		for _, doc := range file.Docs {
			// The parser emits directives as separate entries. They are a
			// preamble, not a document; nil bodies still count as empty documents.
			if doc.Body != nil && doc.Body.Type() == ast.DirectiveType {
				continue
			}
			documents++
		}
		if documents > 1 {
			return errors.New("expected a single YAML/JSON document")
		}
	}
	// Keep the existing value decoding, including empty-input and number behavior.
	return UnmarshalYAMLOrJSON(data, v)
}
