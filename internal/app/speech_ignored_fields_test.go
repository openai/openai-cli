package app

import (
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSpeechStreamsLargeIgnoredFields(t *testing.T) {
	// The source generates bytes incrementally, so allocations belong to the
	// response path rather than a payload-sized fixture or output buffer.
	const size = (32 << 20) + 1
	const completion = `{"type":"speech.audio.done"}`
	for _, field := range []struct{ name, prefix string }{
		{"comment", "\ufeff:"},
		{"unknown field", "id: "},
		{"unknown field name", ""},
		{"replaced event name", "event: error\nevent: error"},
	} {
		for _, mode := range []string{"raw", "jsonl", "file"} {
			t.Run(field.name+"/"+mode, func(t *testing.T) {
				wire := func() io.Reader {
					return io.MultiReader(strings.NewReader(field.prefix), &speechRepeatedByteReader{remaining: size},
						strings.NewReader("\r\ndata: "+completion+"\r\n\r\n"))
				}
				response, body := testSpeechResponse(t, t.Context(), "", ShowJSONOpts{Format: mode, ExplicitFormat: true, Stderr: io.Discard})
				body.Reader = wire()
				outfile := ""
				if mode == "file" {
					outfile = filepath.Join(t.TempDir(), "speech.sse")
				}
				got := sha256.New()
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				_, err := WriteBinaryResponse(response, got, outfile)
				runtime.ReadMemStats(&after)
				require.NoError(t, err)
				require.True(t, body.closed)
				// This is an allocation regression allowance, not an input limit.
				// Retaining the ignored line allocates well over its 32 MiB size.
				require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(4<<20))
				if mode == "file" {
					require.Equal(t, sha256.New().Sum(nil), got.Sum(nil), "file output must leave stdout empty")
					file, err := os.Open(outfile)
					require.NoError(t, err)
					defer file.Close()
					_, err = io.Copy(got, file)
					require.NoError(t, err)
				}
				want := sha256.New()
				if mode == "jsonl" {
					_, err = io.WriteString(want, completion+"\n")
				} else {
					_, err = io.Copy(want, wire())
				}
				require.NoError(t, err)
				require.Equal(t, want.Sum(nil), got.Sum(nil))
			})
		}
	}
}

type speechRepeatedByteReader struct{ remaining int }

func (r *speechRepeatedByteReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.remaining)
	for i := range p[:n] {
		p[i] = 'a'
	}
	r.remaining -= n
	return n, nil
}
