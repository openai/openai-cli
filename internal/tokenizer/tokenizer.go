// Package tokenizer adapts embedded text encodings for local CLI token inspection.
package tokenizer

import (
	_ "embed"
	"errors"
	"unicode/utf8"
)

// MaxInputBytes bounds this local utility's input and result allocations.
// It does not limit API requests or guarantee short execution for unbroken text.
const MaxInputBytes = 1 << 20

const DefaultEncoding = "o200k_base"

// SupportedEncodings returns exact encoding names in presentation order.
func SupportedEncodings() []string {
	names := make([]string, len(encodingDefinitions))
	for i := range encodingDefinitions {
		names[i] = encodingDefinitions[i].name
	}
	return names
}

// IsSupportedEncoding checks an exact encoding name without loading vocabulary data.
func IsSupportedEncoding(name string) bool {
	return encodingDefinitionFor(name) != nil
}

// Licenses retains the tokenizer dependencies' distribution notices in the binary.
//
//go:embed LICENSES.txt
var Licenses string

// Result preserves the encoding's exact token IDs and byte fragments when inspected.
// A fragment can contain only part of a UTF-8 character.
type Result struct {
	Encoding   string
	InputBytes int
	TokenCount int
	IDs        []uint
	Fragments  []string
}

// Encode treats special-token markers as ordinary text and preserves input bytes.
// It does not normalize Unicode, strip a BOM, or modify whitespace.
// Calls are synchronous. The preview worker handles cancellation.
func Encode(text, encoding string, inspect bool) (Result, error) {
	if len(text) > MaxInputBytes {
		return Result{}, errors.New("tokenizer input exceeds the 1 MiB limit")
	}
	if !utf8.ValidString(text) {
		return Result{}, errors.New("tokenizer input must be valid UTF-8")
	}
	encoder, err := loadEncoding(encoding)
	if err != nil {
		return Result{}, err
	}
	return encoder.encode(text, encoding, inspect)
}

func (e *textEncoding) encode(text, name string, inspect bool) (Result, error) {
	result := Result{Encoding: name, InputBytes: len(text)}
	if inspect {
		result.IDs, result.Fragments = []uint{}, []string{}
	}
	offset := 0
	yield := func(id int) bool {
		if id < 0 || id >= len(e.fragments) {
			return false
		}
		fragment := e.fragments[id]
		if fragment == "" || len(fragment) > len(text)-offset || text[offset:offset+len(fragment)] != fragment {
			return false
		}
		offset += len(fragment)
		result.TokenCount++
		if inspect {
			result.IDs = append(result.IDs, uint(id))
			result.Fragments = append(result.Fragments, fragment)
		}
		return true
	}
	err := e.eachPiece(text, func(piece string) error {
		if id, ranked := e.ranks[piece]; ranked {
			if !yield(id) {
				return errors.New("tokenizer could not preserve input bytes")
			}
		} else if len(piece) >= longPieceBytes {
			if !e.mergeLongPiece(piece, yield) {
				return errors.New("tokenizer could not preserve input bytes")
			}
		} else {
			ids, err := e.encodePiece(piece)
			if err != nil {
				return errors.New("could not tokenize input")
			}
			for _, id := range ids {
				if !yield(id) {
					return errors.New("tokenizer could not preserve input bytes")
				}
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	// The BPE dependency ignores regex errors internally. Both modes reject
	// partial results, including any unmatched outer-regex suffix or gap.
	if offset != len(text) {
		return Result{}, errors.New("tokenizer could not preserve input bytes")
	}
	return result, nil
}

// Iterate exact reference pieces. Count never retains a whole-input token list.
func (e *textEncoding) eachPiece(text string, consume func(string) error) error {
	if e.ascii != nil && isASCII(text) {
		for len(text) > 0 {
			piece := e.asciiPiece(text)
			if piece == "" {
				// Only the final whitespace alternatives need lookahead.
				// Keep the last space before non-space for the next piece
				// unless that would leave the current match empty.
				n := 0
				for n < len(text) && asciiSpace(text[n]) {
					n++
				}
				if n == 0 {
					return errors.New("could not tokenize input")
				}
				if n > 1 && n < len(text) {
					n--
				}
				piece = text[:n]
			}
			if err := consume(piece); err != nil {
				return err
			}
			text = text[len(piece):]
		}
		return nil
	}
	match, err := e.split.FindStringMatch(text)
	runeOffset := 0
	for err == nil && match != nil {
		// regexp2 measures matches in runes. Count each rune's UTF-8 width
		// once to slice the validated input without allocating match.String().
		if match.Index != runeOffset || match.Length == 0 {
			return errors.New("tokenizer could not preserve input bytes")
		}
		byteLen := 0
		for _, r := range match.Runes() {
			byteLen += utf8.RuneLen(r)
		}
		if byteLen > len(text) {
			return errors.New("tokenizer could not preserve input bytes")
		}
		if err := consume(text[:byteLen]); err != nil {
			return err
		}
		text = text[byteLen:]
		runeOffset += match.Length
		match, err = e.split.FindNextMatch(match)
	}
	if err != nil {
		return errors.New("could not tokenize input")
	}
	return nil
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func asciiSpace(b byte) bool {
	return b == ' ' || b >= '\t' && b <= '\r'
}

// Scan words directly to avoid running the regexp over long letter runs.
// All four patterns allow a single leading space before a word. Leave other
// prefixes and non-word alternatives to the usual matcher.
func (e *textEncoding) asciiPiece(text string) string {
	start := 0
	if text[0] == ' ' && len(text) > 1 {
		start++
	}
	n := start
	switch {
	case e.splitCase:
		// Both o200k word alternatives accept capitals followed by lowercase.
		for n < len(text) && 'A' <= text[n] && text[n] <= 'Z' {
			n++
		}
		for n < len(text) && 'a' <= text[n] && text[n] <= 'z' {
			n++
		}
	case e.legacy && '0' <= text[n] && text[n] <= '9':
		for n < len(text) && '0' <= text[n] && text[n] <= '9' {
			n++
		}
	default:
		for n < len(text) && asciiLetter(text[n]) {
			n++
		}
	}
	if n == start {
		return e.ascii.FindString(text)
	}
	if e.splitCase && n < len(text) && text[n] == '\'' {
		// Replay the last letter so the pattern decides whether to
		// include a trailing contraction.
		n += len(e.ascii.FindString(text[n-1:])) - 1
	}
	return text[:n]
}

func asciiLetter(b byte) bool {
	return 'A' <= b && b <= 'Z' || 'a' <= b && b <= 'z'
}
