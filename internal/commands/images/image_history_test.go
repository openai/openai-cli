package images

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func historyTestImage(t *testing.T) imageHistoryFile {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 24, 12))
	img.Set(11, 5, color.White)
	require.NoError(t, png.Encode(&buf, img))
	path := filepath.Join(t.TempDir(), "unchanged.png")
	require.NoError(t, os.WriteFile(path, buf.Bytes(), 0600))
	sum := sha256.Sum256(buf.Bytes())
	return imageHistoryFile{Path: path, SHA256: hex.EncodeToString(sum[:])}
}
func TestImageHistoryConcurrentSavesAndScopedClear(t *testing.T) {
	parent := t.TempDir()
	store := imageHistoryStore{parent, "project-a"}
	other := imageHistoryStore{parent, "project-b"}
	fixture := historyTestImage(t)
	entry := imageHistoryEntry{Operation: "generate", Files: []imageHistoryFile{fixture}, Request: map[string]json.RawMessage{"prompt": json.RawMessage(`"sample"`)}}
	require.NoError(t, other.record(t.Context(), entry))
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); errs <- store.record(t.Context(), entry) }()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	records, err := store.list(t.Context(), true)
	require.NoError(t, err)
	require.Len(t, records, 8)
	// A fresh result created after confirmation must survive the earlier clear.
	require.NoError(t, store.record(t.Context(), entry))
	require.NoError(t, store.clear(t.Context(), records))
	records, err = store.list(t.Context(), true)
	require.NoError(t, err)
	require.Len(t, records, 1)
	records, err = other.list(t.Context(), true)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.FileExists(t, fixture.Path)
}
func TestImageHistoryPreservesNonUTF8Filename(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows requires Unicode paths")
	}
	fixture := historyTestImage(t)
	path := filepath.Join(filepath.Dir(fixture.Path), "image-\xff.png")
	// macOS filesystems can prohibit byte sequences that Linux filesystems preserve.
	// Verify the metadata round-trip on both; exercise the original file when supported.
	renameErr := os.Rename(fixture.Path, path)
	fixture.Path = path
	store := imageHistoryStore{t.TempDir(), "project"}
	require.NoError(t, store.record(t.Context(), imageHistoryEntry{Files: []imageHistoryFile{fixture}}))
	records, err := store.list(t.Context(), false)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, path, records[0].Files[0].Path)
	var output bytes.Buffer
	if renameErr == nil {
		require.NoError(t, exportHistoryResult(t.Context(), &output, records[0].Files[0]))
	} else if runtime.GOOS != "darwin" {
		require.NoError(t, renameErr)
	}
}

func TestImageHistoryRemoveOneGalleryVariantKeepsOriginal(t *testing.T) {
	m := pickerForTest(t)
	fixture := historyTestImage(t)
	e := imageHistoryEntry{Files: []imageHistoryFile{fixture}}
	m.hasImages, m.focus = true, "images"
	w := imagePickerWorkspace{}
	entry := imagePickerWorkspaceImage{file: (imageHistoryRow{entry: &e}).saved()}
	w.appendImage(entry)
	w.appendImage(entry)
	w.selected = 1
	w.removeSelectedGalleryImage(m)
	require.Len(t, w.images, 1)
	require.Zero(t, w.selected)
	require.True(t, m.hasImages)
	require.FileExists(t, fixture.Path)
	w.removeSelectedGalleryImage(m)
	require.Empty(t, w.images)
	require.False(t, m.hasImages)
	require.FileExists(t, fixture.Path)
}
func TestImageHistoryRejectsChangedOutputBeforeExport(t *testing.T) {
	f := historyTestImage(t)
	var out bytes.Buffer
	require.NoError(t, exportHistoryResult(t.Context(), &out, f))
	original, err := os.ReadFile(f.Path)
	require.NoError(t, err)
	require.Equal(t, original, out.Bytes())
	require.NoError(t, os.WriteFile(f.Path, []byte("replacement"), 0600))
	out.Reset()
	require.Error(t, exportHistoryResult(t.Context(), &out, f))
	require.Empty(t, out.Bytes())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, exportHistoryResult(ctx, &out, f))
	require.Empty(t, out.Bytes())
}
func TestImageHistorySafeMetadataAndRecipe(t *testing.T) {
	for _, alias := range []string{"-", "/dev/fd/0", "/dev/stdin", "@-"} {
		_, ok := historySourcePath(alias)
		require.False(t, ok, "read-once source %q cannot produce a reusable recipe", alias)
	}

	usage := historyUsage(gjson.Parse(`{"total_tokens":17,"input_tokens_details":{"image_tokens":10,"private":"do-not-copy"},"provider":"secret"}`))
	require.JSONEq(t, `{"total_tokens":17,"input_tokens_details":{"image_tokens":10}}`, string(usage))
	e := imageHistoryEntry{Operation: "generate", Request: map[string]json.RawMessage{"prompt": json.RawMessage(`"user's cat\n$(echo NEVER_EXECUTE)"`), "n": json.RawMessage("2")}}
	for _, language := range []string{"json", "curl", "python", "node"} {
		var out bytes.Buffer
		require.NoError(t, writeHistoryRecipe(&out, e, language))
		require.Contains(t, out.String(), "NEVER_EXECUTE")
		if language == "curl" {
			require.Contains(t, out.String(), "--data-binary")
		}
	}
}
func TestImageHistoryComparisonAndRestoreWithoutRequest(t *testing.T) {
	f := historyTestImage(t)
	e := imageHistoryEntry{Operation: "generate", Files: []imageHistoryFile{f}, Request: map[string]json.RawMessage{"prompt": json.RawMessage(`"review me"`), "quality": json.RawMessage(`"low"`), "size": json.RawMessage(`"1024x1024"`)}}
	row := imageHistoryRow{entry: &e}
	out, err := os.CreateTemp(t.TempDir(), "screen")
	require.NoError(t, err)
	defer out.Close()
	first, err := historyComparison(t.Context(), out, []imageHistoryRow{row}, 1, 60, 22)
	require.NoError(t, err)
	zoomed, err := historyComparison(t.Context(), out, []imageHistoryRow{row}, 4, 60, 22)
	require.NoError(t, err)
	require.NotEqual(t, first, zoomed)
	require.Contains(t, strings.Join(first, ""), "unchanged.png")
	m := pickerForTest(t)
	m.restoreHistoryDraft(e)
	require.Equal(t, "review me", string(m.draft))
	require.Equal(t, "low", m.settings.quality)
	require.Empty(t, m.result.Args)
}

func TestImageHistoryFlagsUnrecordedMultipartInputs(t *testing.T) {
	for _, body := range []map[string]any{
		{"mask": "private stdin"}, {"markup": "private stdin"}, {"image": []any{"first", "another"}},
	} {
		capture := imageHistoryCapture{entry: imageHistoryEntry{Request: map[string]json.RawMessage{"image": json.RawMessage(`["/first"]`)}}}
		capture.multipartSettings(body)
		require.True(t, capture.entry.IncompleteRecipe)
		require.NotContains(t, capture.entry.Request, "mask")
		require.NotContains(t, capture.entry.Request, "markup")
	}
}
