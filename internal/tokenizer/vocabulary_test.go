package tokenizer

import (
	"bytes"
	"compress/gzip"
	"testing"

	"github.com/tiktoken-go/tokenizer/codec"
)

// Keep the source dependency pinned and independently check every record,
// including raw tokens that are not complete UTF-8 sequences.
func TestPackedVocabularyMatchesCodec(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func() *codec.Codec
	}{
		{"o200k_base", codec.NewO200kBase},
		{"cl100k_base", codec.NewCl100kBase},
		{"r50k_base", codec.NewR50kBase},
		{"p50k_base", codec.NewP50kBase},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := tc.open()
			source.SetErrorMode(codec.ErrorModeNone)
			enc, err := loadEncoding(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			for id, got := range enc.fragments {
				want, err := source.Decode([]uint{uint(id)})
				if tc.name == "p50k_base" && id == 50256 {
					if err == nil || got != "" {
						t.Fatal("expected a gap at 50256")
					}
					continue
				}
				if err != nil || got != want {
					t.Fatalf("rank %d has bytes %x, want %x (decode error %v)", id, got, want, err)
				}
			}
			end := uint(len(enc.fragments))
			for _, id := range []uint{end, end + 1, ^uint(0)} {
				if _, err := source.Decode([]uint{id}); err == nil {
					t.Fatalf("unexpected source token at rank %d", id)
				}
			}
		})
	}
}

func TestPackedVocabularyRejectsDamage(t *testing.T) {
	pack := func(raw string) string {
		var b bytes.Buffer
		out := gzip.NewWriter(&b)
		if _, err := out.Write([]byte(raw)); err != nil {
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	var raw bytes.Buffer
	for i := 0; i < 256; i++ {
		raw.WriteByte(1)
		raw.WriteByte(byte(i))
	}
	raw.WriteByte(0)
	valid := raw.String()
	encoded := pack(valid)
	def := encodingDefinition{maximum: 256, gap: 256, rawSize: len(valid), vocabulary: encoded}
	if _, _, err := loadVocabulary(&def); err != nil {
		t.Fatal(err)
	}
	corrupt := []byte(encoded)
	corrupt[len(corrupt)-8] ^= 1
	checkRejected := func(name, data string, size int) {
		t.Run(name, func(t *testing.T) {
			def.vocabulary, def.rawSize = data, size
			if _, _, err := loadVocabulary(&def); err == nil {
				t.Fatal("accepted damaged vocabulary")
			}
		})
	}
	checkRejected("bad header", "invalid", len(valid))
	checkRejected("checksum", string(corrupt), len(valid))
	checkRejected("truncated gzip", encoded[:len(encoded)-1], len(valid))
	checkRejected("undersized", encoded, len(valid)+1)
	checkRejected("oversized", encoded, len(valid)-1)
	for _, tc := range []struct{ name, raw string }{
		{"missing rank", valid[:512]},
		{"extra rank", valid + "\x01x"},
		{"empty token", "\x00" + valid[2:]},
		{"duplicate", "\x01\x01" + valid[2:]},
		{"truncated token", valid[:510] + "\x03x"},
		{"missing byte", valid[:510] + "\x02aa\x00"},
		{"filled gap", valid[:512] + "\x01x"},
	} {
		checkRejected(tc.name, pack(tc.raw), len(tc.raw))
	}
}
