package tokenizer

import (
	"errors"
	"fmt"
	"regexp"
	"sync"

	"github.com/dlclark/regexp2"
	tokenizerdata "github.com/openai/openai-cli/generated/tokenizer"
	bpe "github.com/pkoukk/tiktoken-go"
	"github.com/tiktoken-go/tokenizer/codec"
)

const unsupportedEncodingMessage = "unsupported encoding; choose o200k_base, cl100k_base, r50k_base, or p50k_base"

// textEncoding owns immutable vocabulary data and the pinned pre-tokenizer.
// Library BPE construction is lazy because exact ranked pieces need no merge.
type textEncoding struct {
	split     *regexp2.Regexp
	ascii     *regexp.Regexp
	ranks     map[string]int
	fragments []string
	bpeOnce   sync.Once
	bpe       *bpe.Tiktoken
	bpeErr    error
}

type encodingCache struct {
	once  sync.Once
	value *textEncoding
	err   error
}

type encodingDefinition struct {
	name    string
	source  func() *codec.Codec
	maximum int
	gap     int
	cache   encodingCache
}

// p50k's ordinary vocabulary skips the end-of-text special token at 50256.
// These explicit bounds come from the embedded, fingerprinted vocabularies.
var encodingDefinitions = [...]encodingDefinition{
	{name: DefaultEncoding, source: codec.NewO200kBase, maximum: 199997, gap: -1},
	{name: "cl100k_base", source: codec.NewCl100kBase, maximum: 100255, gap: -1},
	{name: "r50k_base", source: codec.NewR50kBase, maximum: 50255, gap: -1},
	{name: "p50k_base", source: codec.NewP50kBase, maximum: 50280, gap: 50256},
}

func encodingDefinitionFor(name string) *encodingDefinition {
	for i := range encodingDefinitions {
		if encodingDefinitions[i].name == name {
			return &encodingDefinitions[i]
		}
	}
	return nil
}

func loadEncoding(name string) (*textEncoding, error) {
	if definition := encodingDefinitionFor(name); definition != nil {
		return definition.cache.load(name)
	}
	return nil, errors.New(unsupportedEncodingMessage)
}

// Prepare initializes the cached vocabulary and BPE engine for an encoding.
// Encode initializes them on demand when Prepare has not run.
func Prepare(encoding string) error {
	enc, err := loadEncoding(encoding)
	if err != nil {
		return err
	}
	return enc.prepareBPE()
}

func (c *encodingCache) load(name string) (*textEncoding, error) {
	c.once.Do(func() { c.value, c.err = initializeEncoding(name) })
	return c.value, c.err
}

func initializeEncoding(name string) (*textEncoding, error) {
	definition := encodingDefinitionFor(name)
	if definition == nil {
		return nil, errors.New(unsupportedEncodingMessage)
	}
	source, maximum := definition.source(), definition.maximum
	// Individual tokens can contain only part of a UTF-8 character. Keep their original bytes.
	source.SetErrorMode(codec.ErrorModeNone)

	ranks := make(map[string]int, maximum+1)
	fragments := make([]string, maximum+1)
	for id := 0; id <= maximum; id++ {
		piece, err := source.Decode([]uint{uint(id)})
		if id == definition.gap {
			if err == nil {
				return nil, fmt.Errorf("unexpected embedded token %d", id)
			}
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("invalid embedded token %d: %w", id, err)
		}
		if piece == "" {
			return nil, fmt.Errorf("empty embedded token %d", id)
		}
		if _, duplicate := ranks[piece]; duplicate {
			return nil, fmt.Errorf("duplicate embedded token %d", id)
		}
		ranks[piece], fragments[id] = id, piece
	}
	for _, id := range []uint{uint(maximum + 1), uint(maximum + 2), ^uint(0)} {
		if _, err := source.Decode([]uint{id}); err == nil {
			return nil, fmt.Errorf("unexpected embedded token %d", id)
		}
	}
	for value := 0; value < 256; value++ {
		if _, ok := ranks[string([]byte{byte(value)})]; !ok {
			return nil, fmt.Errorf("missing embedded byte token %d", value)
		}
	}
	pattern, err := encodingPattern(name)
	if err != nil {
		return nil, err
	}
	split, err := regexp2.Compile(pattern, regexp2.None)
	if err != nil {
		return nil, err
	}
	asciiPattern, err := piecePattern(name, true)
	if err != nil {
		return nil, err
	}
	ascii, err := regexp.Compile("^(?:" + asciiPattern + ")")
	if err != nil {
		return nil, err
	}
	return &textEncoding{split: split, ascii: ascii, ranks: ranks, fragments: fragments}, nil
}

func (e *textEncoding) prepareBPE() error {
	e.bpeOnce.Do(func() {
		// The outer matcher passes complete pre-tokenizer pieces. The BPE engine
		// merges each piece without splitting it again.
		core, err := bpe.NewCoreBPE(e.ranks, map[string]int{}, `(?s:\A.+\z)`)
		if err != nil {
			e.bpeErr = err
			return
		}
		e.bpe = bpe.NewTiktoken(core, nil, nil)
	})
	return e.bpeErr
}

func (e *textEncoding) encodePiece(piece string) ([]int, error) {
	if err := e.prepareBPE(); err != nil {
		return nil, err
	}
	// Ordinary encoding never activates special markers, loaders, or downloads.
	return e.bpe.EncodeOrdinary(piece), nil
}

func encodingPattern(name string) (string, error) {
	return piecePattern(name, false)
}

// Both engines use the same ordered alternatives and quantifiers. The ASCII
// path supplies smaller classes and handles the final lookahead in Go.
func piecePattern(name string, ascii bool) (string, error) {
	letter, number, whitespace := tokenizerdata.Unicode16Letters, tokenizerdata.Unicode16Numbers, tokenizerdata.Unicode16Whitespace
	upper, lower := tokenizerdata.Unicode16Upper, tokenizerdata.Unicode16Lower
	if ascii {
		letter, number, whitespace = "A-Za-z", "0-9", `\x09-\x0D `
		upper, lower = "A-Z", "a-z"
	}
	// Explicit classes avoid compiler-dependent Unicode case folding.
	contraction := `'(?:[sSſ]|[tT]|[rR][eE]|[vV][eE]|[mM]|[lL][lL]|[dD])`
	letters, numbers := "["+letter+"]", "["+number+"]"
	upper, lower = "["+upper+"]", "["+lower+"]"
	space := "[" + whitespace + "]"
	other := "[^" + whitespace + letter + number + "]"
	prefix := `[^\r\n` + letter + number + `]`
	spaces := ""
	if !ascii {
		spaces = "|" + space + `+(?![^` + whitespace + `])|` + space + `+`
	}
	suffix := space + `*[\r\n]+` + spaces
	switch name {
	case "r50k_base", "p50k_base":
		// Legacy contractions are case-sensitive. Numbers have no three-digit cap.
		return `'s|'t|'re|'ve|'m|'ll|'d| ?` + letters + `+| ?` + numbers + `+| ?` +
			other + `+` + spaces, nil
	case "cl100k_base":
		return contraction + `|` + prefix + `?` + letters + `+|` + numbers + `{1,3}| ?` + other + `+[\r\n]*|` + suffix, nil
	case "o200k_base":
		return prefix + `?` + upper + `*` + lower + `+(?:` + contraction + `)?|` +
			prefix + `?` + upper + `+` + lower + `*(?:` + contraction + `)?|` +
			numbers + `{1,3}| ?` + other + `+[\r\n/]*|` + suffix, nil
	default:
		return "", errors.New(unsupportedEncodingMessage)
	}
}
