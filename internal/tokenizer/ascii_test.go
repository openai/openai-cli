package tokenizer

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func TestASCIIPiecesMatchPinnedPattern(t *testing.T) {
	var pairs strings.Builder
	for i := range 128 {
		for j := range 128 {
			pairs.WriteByte(byte(i))
			pairs.WriteByte(byte(j))
		}
	}
	inputs := []string{
		pairs.String(), "", "helloWorld I'LL we're he'd I'm WE'Ve 'T 's can't", "1234567890123456",
		" \t  a\t \v\f123  \r\n \r  z\r\n ", "==>\r/\n/\r\n\n 123...//\n",
		strings.Repeat("Z", 32768), strings.Repeat(" ", 4096) + "!", strings.Repeat(" \n ", 4096) + "x",
	}
	const alphabet = "AaZdSLrRetv'1?+/._ \t\v\r\n\f"
	rng := rand.New(rand.NewPCG(16, 42))
	for range 256 {
		b := make([]byte, rng.IntN(512))
		for i := range b {
			b[i] = alphabet[rng.IntN(len(alphabet))]
		}
		inputs = append(inputs, string(b))
	}
	for _, name := range SupportedEncodings() {
		t.Run(name, func(t *testing.T) {
			enc, err := loadEncoding(name)
			if err != nil {
				t.Fatal(err)
			}
			if enc.ascii == nil {
				t.Fatal("ASCII pattern was not initialized")
			}
			for i, input := range inputs {
				match, err := enc.split.FindStringMatch(input)
				offset := 0
				check := func(piece string) error {
					if err != nil || match == nil || match.String() != piece {
						t.Fatalf("case %d at byte %d: unexpected piece %q, reference %v, error %v", i, offset, piece, match, err)
					}
					offset += len(piece)
					match, err = enc.split.FindNextMatch(match)
					return nil
				}
				if splitErr := enc.eachPiece(input, check); splitErr != nil || err != nil || match != nil || offset != len(input) {
					t.Fatalf("case %d ended at byte %d of %d: %v, %v", i, offset, len(input), splitErr, err)
				}
			}
			reference := &textEncoding{split: enc.split, ranks: enc.ranks, fragments: enc.fragments}
			for _, input := range []string{pairs.String(), strings.Repeat("x[1]=f(i+2);\n", 100), strings.Repeat("A1 ", 4096) + "世界\nA1"} {
				for _, inspect := range []bool{false, true} {
					want, err := reference.encode(input, name, inspect)
					if err != nil {
						t.Fatal(err)
					}
					got, err := enc.encode(input, name, inspect)
					if err != nil || !reflect.DeepEqual(got, want) {
						t.Fatalf("encoding mismatch for %d bytes with inspect=%t: %v", len(input), inspect, err)
					}
				}
			}
		})
	}
}

func BenchmarkCountShortPieces(b *testing.B) {
	for _, sample := range []struct{ name, pattern string }{
		{"alternating", "a1"}, {"code", "x[1]=f(i+2);\n"}, {"prose", "This is a line of text.\n"},
	} {
		b.Run(sample.name, func(b *testing.B) {
			text := strings.Repeat(sample.pattern, MaxInputBytes/len(sample.pattern))
			if _, err := Encode(text, DefaultEncoding, false); err != nil {
				b.Fatal(err)
			}
			b.SetBytes(int64(len(text)))
			b.ReportAllocs()
			for b.Loop() {
				if _, err := Encode(text, DefaultEncoding, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
