package tokenizer

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func TestMergeTreeOverlappingPairs(t *testing.T) {
	for _, name := range SupportedEncodings() {
		t.Run(name, func(t *testing.T) {
			enc, err := loadEncoding(name)
			if err != nil {
				t.Fatal(err)
			}
			// Both paths bypass merging for a piece already in the vocabulary.
			// Exercise the tree on all other short binary words to stress
			// overlapping ties and updates on either side of a removed boundary.
			for n := 1; n <= 9; n++ {
				for mask := 0; mask < 1<<n; mask++ {
					word := make([]byte, n)
					for i := range word {
						word[i] = 'a' + byte(mask>>i&1)
					}
					piece := string(word)
					if _, exact := enc.ranks[piece]; exact {
						continue
					}
					want, err := enc.encodePiece(piece)
					if err != nil {
						t.Fatal(err)
					}
					var got []int
					enc.mergeLongPiece(piece, func(id int) bool {
						got = append(got, id)
						return true
					})
					if !slices.Equal(got, want) {
						t.Fatalf("%q IDs = %v, want %v", piece, got, want)
					}
				}
			}
		})
	}
}

func TestLongPieceMatchesLibrary(t *testing.T) {
	for _, name := range SupportedEncodings() {
		t.Run(name, func(t *testing.T) {
			enc, err := loadEncoding(name)
			if err != nil {
				t.Fatal(err)
			}
			texts := []string{
				strings.Repeat("a", longPieceBytes-1),
				strings.Repeat("a", longPieceBytes),
				strings.Repeat("a", longPieceBytes+1),
				strings.Repeat("abbaab", 174),
				strings.Repeat(" ", 513) + "\r\n",
				strings.Repeat("1234567890", 111),
				strings.Repeat("日本語", 91),
				strings.Repeat("👍", 127),
				"<|endoftext|>" + strings.Repeat("é", 301) + "'re",
			}
			// Vary the leaf depth and the order of overlapping runs.
			rng := rand.New(rand.NewPCG(27, 14))
			for _, n := range []int{511, 512, 513, 1023, 1024, 1025} {
				word := make([]byte, n)
				for i := range word {
					const alphabet = "aaaaabbbcdef"
					word[i] = alphabet[rng.IntN(len(alphabet))]
				}
				texts = append(texts, string(word))
			}
			for _, text := range texts {
				// Compare the exact pre-tokenizer matches on both sides of
				// the threshold, including runs that split into many pieces.
				var want []uint
				m, err := enc.split.FindStringMatch(text)
				for m != nil && err == nil {
					ids, mergeErr := enc.encodePiece(m.String())
					if mergeErr != nil {
						t.Fatal(mergeErr)
					}
					for _, id := range ids {
						want = append(want, uint(id))
					}
					m, err = enc.split.FindNextMatch(m)
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := Encode(text, name, true)
				if err != nil || !slices.Equal(got.IDs, want) || strings.Join(got.Fragments, "") != text {
					t.Fatalf("inspection differs from reference for %.16q (%d bytes): %v", text, len(text), err)
				}
				count, err := Encode(text, name, false)
				if err != nil || count.TokenCount != len(want) || count.IDs != nil || count.Fragments != nil {
					t.Fatalf("count differs from reference for %.16q (%d bytes): %v", text, len(text), err)
				}
			}
		})
	}
}

func BenchmarkCount(b *testing.B) {
	if err := Prepare(DefaultEncoding); err != nil {
		b.Fatal(err)
	}
	for _, n := range []int{64, 256, 1024, 8192, 65536} {
		b.Run(fmt.Sprintf("repeated-%d", n), func(b *testing.B) {
			text := strings.Repeat("a", n)
			b.SetBytes(int64(n))
			for b.Loop() {
				if _, err := Encode(text, DefaultEncoding, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	b.Run("prose", func(b *testing.B) {
		text := strings.Repeat("The quick brown fox jumps over the lazy dog.\n", 1456)
		b.SetBytes(int64(len(text)))
		for b.Loop() {
			if _, err := Encode(text, DefaultEncoding, false); err != nil {
				b.Fatal(err)
			}
		}
	})
}
