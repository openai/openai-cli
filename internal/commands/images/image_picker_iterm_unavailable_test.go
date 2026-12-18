package images

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/png"
	"testing"

	"github.com/openai/openai-cli/internal/imageoutput"
	"github.com/openai/openai-cli/internal/terminalimage"
	"github.com/stretchr/testify/require"
)

// Extreme aspect ratios must not turn an unavailable preview into millions of
// logical gallery rows. Keep cases sequential to bound decoding memory.
func TestImagePickerITermUnavailableGallery(t *testing.T) {
	for _, height := range []int{1 << 14, 16 << 20} {
		t.Run(fmt.Sprint(height), func(t *testing.T) {
			var encoded bytes.Buffer
			require.NoError(t, png.Encode(&encoded, image.NewGray(image.Rect(0, 0, 1, height))))
			response := []byte(`{"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(encoded.Bytes()) + `"}]}`)
			saved, err := imageoutput.SaveResponse(t.Context(), response, t.TempDir(), "synthetic")
			require.NoError(t, err)
			require.Len(t, saved, 1)
			decoded, err := terminalimage.ReadSavedMatching(t.Context(), saved[0].Path, saved[0].SHA256)
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, 1, height), decoded.Bounds())
			m, w := browserForTest(t, 80, 24)
			w.iterm = true
			w.regionViewport = interactiveImageSize{80, 24, 1, 2}
			columns := imagePickerInlinePreviewColumns(decoded.Bounds(), w.regionViewport, "iterm")
			require.Zero(t, columns)
			// This is the arrival state produced by saved() when columns == 0.
			w.appendImage(imagePickerWorkspaceImage{file: saved[0], protocol: "iterm", regionBounds: decoded.Bounds(), columns: columns, rows: []string{"Preview unavailable. Open the saved file; no need to generate again."}})
			for _, size := range []interactiveImageSize{{80, 24, 1, 2}, {80, 24, 1, 2}, {120, 40, 1, 2}, {80, 24, 1, 2}} {
				m.width, m.height = size.width, size.height
				w.fitRegionImage(0, size)
				require.Zero(t, w.images[0].columns)
				require.Zero(t, w.images[0].nativeRows)
				require.Equal(t, &size, w.images[0].unavailableSize)
				w.layoutGallery(m)
				require.Empty(t, w.nativeDisplay)
				require.Len(t, w.displayRows, 1)
				require.Contains(t, w.displayRows[0], "Preview unavailable")
			}
		})
	}
}

func TestImagePickerITermStackedGalleryPreservesPreparedWidth(t *testing.T) {
	m, w := browserForTest(t, 80, 24)
	w.regionViewport = interactiveImageSize{80, 24, 1, 2}
	w.appendImage(imagePickerWorkspaceImage{
		protocol: "iterm", regionBounds: image.Rect(0, 0, 32, 32), columns: 32,
	})
	for range 2 {
		w.fitRegionImage(0, w.regionViewport)
		require.Equal(t, 32, w.images[0].columns)
		require.Equal(t, 16, w.images[0].nativeRows)
		require.Nil(t, w.images[0].unavailableSize)
		w.layoutGallery(m)
		require.Len(t, w.nativeDisplay, 16)
		w.viewportRows = 3
		w.scroll(100)
		require.Equal(t, 13, w.offset)
	}
}
