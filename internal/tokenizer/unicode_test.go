package tokenizer

import (
	"slices"
	"strings"
	"testing"

	"github.com/dlclark/regexp2"
)

func TestUnicodePiecesMatchPinnedPattern(t *testing.T) {
	for _, name := range SupportedEncodings() {
		t.Run(name, func(t *testing.T) {
			enc, err := loadEncoding(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, text := range []string{
				"\uFEFFa\x00b\r\n e\u0301é \uFFFD 👩🏽‍🚀 日本語 ΑΒΓ 你好\u2028",
				"\u007f\u0080\u07ff\u0800\ud7ff\ue000\uffff\U00010000\U0010ffff",
				strings.Repeat("a1", 1024) + "é",
			} {
				var got, want []string
				match, err := enc.split.FindStringMatch(text)
				for err == nil && match != nil {
					want = append(want, match.String())
					match, err = enc.split.FindNextMatch(match)
				}
				if err != nil {
					t.Fatal(err)
				}
				err = enc.eachPiece(text, func(piece string) error {
					got = append(got, piece)
					return nil
				})
				if err != nil || !slices.Equal(got, want) || strings.Join(got, "") != text {
					t.Fatalf("unexpected pieces for %d bytes: %d pieces, want %d, error %v", len(text), len(got), len(want), err)
				}
			}
		})
	}
}

func TestUnicodePiecesRejectGapsAndEmptyMatches(t *testing.T) {
	for _, pattern := range []string{"é", "(?=é)"} {
		enc := &textEncoding{split: regexp2.MustCompile(pattern, regexp2.None)}
		if err := enc.eachPiece("éxé", func(string) error { return nil }); err == nil {
			t.Errorf("accepted non-contiguous or empty matches for %q", pattern)
		}
	}
}

func BenchmarkCountUnicode(b *testing.B) {
	const mixed = "abc123 \n👩🏽‍🚀 日本語 ΑΒΓ 你好 World"
	for _, sample := range []struct{ name, text string }{
		{"tail", strings.Repeat("a1", 65535) + "é"},
		{"mixed", strings.Repeat(mixed, (128<<10)/len(mixed))},
	} {
		b.Run(sample.name, func(b *testing.B) {
			if _, err := Encode(sample.text, DefaultEncoding, false); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(sample.text)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Encode(sample.text, DefaultEncoding, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
