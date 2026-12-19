package tokenizer

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/dlclark/regexp2"
	tokenizerdata "github.com/openai/openai-cli/generated/tokenizer"
	bpe "github.com/pkoukk/tiktoken-go"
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

	// ASCII word boundaries from piecePattern.
	splitCase bool // o200k splits at lowercase followed by uppercase.
	legacy    bool // r50k and p50k allow unlimited digits.
}

type encodingCache struct {
	once  sync.Once
	value *textEncoding
	err   error
}

type encodingDefinition struct {
	name       string
	prefix     string
	vocabulary string
	rawSize    int
	maximum    int
	gap        int
	cache      encodingCache
}

// p50k's ordinary vocabulary skips the end-of-text special token at 50256.
// These explicit bounds come from the embedded, fingerprinted vocabularies.
var encodingDefinitions = [...]encodingDefinition{
	{
		name: DefaultEncoding, maximum: 199997, gap: -1,
		vocabulary: tokenizerdata.O200kVocabulary,
		rawSize:    tokenizerdata.O200kVocabularySize,
	},
	{
		name: "cl100k_base", maximum: 100255, gap: -1,
		vocabulary: tokenizerdata.Cl100kVocabulary,
		rawSize:    tokenizerdata.Cl100kVocabularySize,
	},
	{
		name: "r50k_base", maximum: 50255, gap: -1,
		vocabulary: tokenizerdata.R50kVocabulary,
		rawSize:    tokenizerdata.R50kVocabularySize,
	},
	{
		name: "p50k_base", maximum: 50280, gap: 50256,
		prefix: tokenizerdata.R50kVocabulary, vocabulary: tokenizerdata.P50kVocabulary,
		rawSize: tokenizerdata.P50kVocabularySize,
	},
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
	ranks, fragments, err := loadVocabulary(definition)
	if err != nil {
		return nil, err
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
	return &textEncoding{
		split: split, ascii: ascii, ranks: ranks, fragments: fragments,
		splitCase: name == "o200k_base",
		legacy:    name == "p50k_base" || name == "r50k_base",
	}, nil
}

// Each record stores a byte count followed by the original token bytes.
// Rank is positional. Zero marks the gap reserved for a special token.
func loadVocabulary(def *encodingDefinition) (map[string]int, []string, error) {
	// Gzip reads concatenated members. Only P50k shares a prefix with R50k.
	var packed io.Reader = strings.NewReader(def.vocabulary)
	if def.prefix != "" {
		packed = io.MultiReader(strings.NewReader(def.prefix), packed)
	}
	source, err := gzip.NewReader(packed)
	if err != nil {
		return nil, nil, fmt.Errorf("open embedded vocabulary: %w", err)
	}
	defer source.Close()
	// Keep the fragments in one immutable string. Reading one extra byte
	// forces gzip to verify its checksum even when the size matches exactly.
	var decoded strings.Builder
	decoded.Grow(def.rawSize)
	size, err := io.Copy(&decoded, io.LimitReader(source, int64(def.rawSize)+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read embedded vocabulary: %w", err)
	}
	if size != int64(def.rawSize) {
		return nil, nil, errors.New("unexpected embedded vocabulary size")
	}
	raw := decoded.String()
	ranks := make(map[string]int, def.maximum+1)
	fragments := make([]string, def.maximum+1)
	for id := range fragments {
		if len(raw) == 0 {
			return nil, nil, fmt.Errorf("missing embedded token %d", id)
		}
		n := int(raw[0])
		raw = raw[1:]
		if id == def.gap {
			if n != 0 {
				return nil, nil, fmt.Errorf("unexpected embedded token %d", id)
			}
			continue
		}
		if n == 0 || n > len(raw) {
			return nil, nil, fmt.Errorf("invalid embedded token length at rank %d", id)
		}
		piece := raw[:n]
		raw = raw[n:]
		if _, duplicate := ranks[piece]; duplicate {
			return nil, nil, fmt.Errorf("duplicate embedded token %d", id)
		}
		ranks[piece], fragments[id] = id, piece
	}
	if len(raw) != 0 {
		return nil, nil, errors.New("extra data in embedded vocabulary")
	}
	for value := 0; value < 256; value++ {
		if _, ok := ranks[string([]byte{byte(value)})]; !ok {
			return nil, nil, fmt.Errorf("missing embedded byte token %d", value)
		}
	}
	return ranks, fragments, nil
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
