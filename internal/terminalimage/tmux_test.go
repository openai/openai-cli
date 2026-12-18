package terminalimage

import (
	"bytes"
	"context"
	"fmt"
	"image/png"
	"io"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"
	"github.com/stretchr/testify/require"
)

func TestTmuxImageRetainsSourcePixels(t *testing.T) {
	img := testImage(t)
	var encoded strings.Builder
	require.NoError(t, EncodeTmuxImage(t.Context(), &encoded, img))

	for _, limit := range []int{64, 8192} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var state kittyTransfers
			var placement string
			w := kittyViewWriter{limit: limit, Writer: writerFunc(func(frame []byte) (int, error) {
				require.LessOrEqual(t, len(frame), limit)
				inner, ok := strings.CutPrefix(string(frame), "\x1bPtmux;")
				require.True(t, ok)
				inner, ok = strings.CutSuffix(inner, "\x1b\\")
				require.True(t, ok)
				inner = strings.ReplaceAll(inner, "\x1b\x1b", "\x1b")
				require.Equal(t, ansi.TmuxPassthrough(inner), string(frame))
				require.Equal(t, 1, strings.Count(inner, "\x1b_G"))
				if inner == "\x1b_Gq=2,m=0;\x1b\\" {
					require.Empty(t, state.completed)
					state.pending = nil
				} else if strings.Contains(inner, "a=p") {
					require.Len(t, state.completed, 1, "place only after the upload finishes")
					placement = inner
				} else {
					if len(state.pending) == 0 {
						require.Contains(t, inner, "i=2130706687")
						require.Contains(t, inner, "f=100")
					}
					state.accept(t, []byte(inner))
				}
				return len(frame), nil
			})}
			view := TmuxImage{ID: 127<<24 | 255, Columns: 64, Rows: TmuxMaxRows}
			require.NoError(t, view.Upload(t.Context(), w, encoded.String(), nil))
			require.Equal(t, "\x1b_Ga=p,U=1,i=2130706687,c=64,r=297,q=2;\x1b\\", placement)
			require.Empty(t, state.pending)
			require.Len(t, state.completed, 1)
			actual, err := png.Decode(bytes.NewReader(state.completed[0]))
			require.NoError(t, err)
			require.Equal(t, img.Bounds(), actual.Bounds())
			for y := range img.Bounds().Dy() {
				for x := range img.Bounds().Dx() {
					require.Equal(t, img.At(x, y), actual.At(x, y))
				}
			}
			row := view.Row(TmuxMaxRows - 1)
			require.Equal(t, 64, RowColumns(row))
			require.True(t, strings.HasPrefix(row, "\x1b[38;5;255m"))
			require.True(t, strings.HasSuffix(row, "\x1b[0m"))
			require.NotEqual(t, kitty.Diacritic(0), kitty.Diacritic(TmuxMaxRows-1))
			for x := range view.Columns {
				require.Contains(t, row, string([]rune{kitty.Placeholder, kitty.Diacritic(296), kitty.Diacritic(x), kitty.Diacritic(127)}))
			}
			require.Equal(t, ansi.TmuxPassthrough("\x1b_Ga=d,d=I,i=2130706687,q=2;\x1b\\"), view.Delete())
		})
	}
}

func TestTmuxImageStopsBeforePlacement(t *testing.T) {
	view := NewTmuxImage(38, 18)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var out bytes.Buffer
	require.ErrorIs(t, view.Upload(ctx, &out, "data", nil), context.Canceled)
	require.Empty(t, out.Bytes())
	require.ErrorIs(t, view.Upload(t.Context(), writerFunc(func(p []byte) (int, error) {
		return len(p) - 1, nil
	}), "data", nil), io.ErrShortWrite)

	writes := 0
	sink := writerFunc(func(p []byte) (int, error) {
		writes++
		if writes == 3 {
			return 0, io.ErrClosedPipe
		}
		return out.Write(p)
	})
	require.ErrorIs(t, view.Upload(t.Context(), sink, strings.Repeat("x", 8192), nil), io.ErrClosedPipe)
	require.NotContains(t, out.String(), "a=p")
	require.True(t, strings.HasSuffix(out.String(), ansi.TmuxPassthrough("\x1b_Gq=2,m=0;\x1b\\")))
}

func TestTmuxImageChecksPaneOnceDuringLargeUpload(t *testing.T) {
	var out bytes.Buffer
	var checks []int
	view := NewTmuxImage(38, 18)
	err := view.Upload(t.Context(), &out, strings.Repeat("x", 256<<10), func() {
		checks = append(checks, out.Len())
	})
	require.NoError(t, err)
	require.Len(t, checks, 1)
	require.Positive(t, checks[0])
	require.Less(t, checks[0], strings.Index(out.String(), "a=p"))
}
