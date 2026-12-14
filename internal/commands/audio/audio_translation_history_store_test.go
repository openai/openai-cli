package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func translationHistoryFixture(t *testing.T, folder, name string, complete bool, pcm []byte, captions map[string]string) string {
	t.Helper()
	directory := filepath.Join(folder, name)
	require.NoError(t, os.Mkdir(directory, 0700))
	metadata := map[string]any{"complete": complete, "sample_rate": 0, "channels": 0, "audio_bytes": len(pcm)}
	if len(pcm) > 0 {
		metadata["sample_rate"], metadata["channels"] = 24000, 1
		header, err := terminalTranslationWAVHeader(int64(len(pcm)), 24000, 1)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(directory, "translation.wav"), append(header, pcm...), 0600))
	}
	for track, text := range captions {
		require.NoError(t, os.WriteFile(filepath.Join(directory, track), []byte(text), 0600))
	}
	manifest, err := json.Marshal(metadata)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "session.json"), manifest, 0600))
	return directory
}

func TestTranslationHistoryListsOnlyExplicitExports(t *testing.T) {
	folder := t.TempDir()
	old := translationHistoryFixture(t, folder, "translation-20261001-120000-12345", true, []byte{1, 2}, map[string]string{"translation.txt": "old"})
	newer := translationHistoryFixture(t, folder, "translation-20261002-120000-ABCDEFG234", false, nil, map[string]string{"original.txt": "source", "translation.txt": "partial"})
	translationHistoryFixture(t, folder, "speech-20261003-120000-12345", true, nil, map[string]string{"translation.txt": "speech"})
	translationHistoryFixture(t, old, "translation-20261004-120000-12345", true, nil, map[string]string{"translation.txt": "nested"})
	translationHistoryFixture(t, folder, "translation-20261301-120000-12345", true, nil, map[string]string{"translation.txt": "bad date"})
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Zero(t, listing.Malformed)
	require.Len(t, listing.Items, 2)
	require.Equal(t, filepath.Base(newer), listing.Items[0].ID)
	require.False(t, listing.Items[0].Complete)
	require.True(t, listing.Items[0].HasOriginal)
	require.True(t, listing.Items[0].HasTranslation)
	require.False(t, listing.Items[0].AudioAvailable)
	require.True(t, listing.Items[1].AudioAvailable)
	require.True(t, listing.Items[1].Complete)
}

func TestTranslationHistoryReadsCurrentExportWithoutChangingIt(t *testing.T) {
	stage, err := newTerminalTranslationStage()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, stage.close()) })
	pcm := []byte{0, 0, 0xff, 0x7f, 0, 0x80, 0x34, 0x12}
	_, err = stage.files[0].Write(pcm)
	require.NoError(t, err)
	text := strings.Repeat("Original 世界\n", 100000) + "LAST CAPTION"
	_, err = stage.files[2].WriteString(text)
	require.NoError(t, err)
	require.NoError(t, stage.finish())
	result := terminalTranslationResult{stage: stage, Complete: false, AudioBytes: int64(len(pcm)), SampleRate: 24000, Channels: 1,
		TranslationPath: filepath.Join(stage.directory, "translation.txt")}
	folder := t.TempDir()
	saved, err := saveTerminalTranslation(t.Context(), result, folder)
	require.NoError(t, err)
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Len(t, listing.Items, 1)
	require.Equal(t, text[:256], listing.Items[0].Preview)
	recording, err := openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, recording.Close()) })
	reader, err := recording.Reader("translation.txt")
	require.NoError(t, err)
	actual, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, text, string(actual))
	original, err := recording.Reader("original.txt")
	require.NoError(t, err)
	require.Zero(t, original.Size())
	audio, err := recording.PCM()
	require.NoError(t, err)
	actual, err = io.ReadAll(audio)
	require.NoError(t, err)
	require.Equal(t, pcm, actual)
	wave, err := recording.Reader("translation.wav")
	require.NoError(t, err)
	actual, err = io.ReadAll(wave)
	require.NoError(t, err)
	onDisk, err := os.ReadFile(filepath.Join(saved, "translation.wav"))
	require.NoError(t, err)
	require.Equal(t, onDisk, actual)
	require.NoError(t, recording.Close())
	require.NoError(t, recording.Close())
	_, err = recording.PCM()
	require.ErrorIs(t, err, os.ErrClosed)
	require.FileExists(t, filepath.Join(saved, "translation.wav"))
	require.FileExists(t, filepath.Join(saved, "translation.txt"))
	require.FileExists(t, filepath.Join(saved, "session.json"))
	require.NoFileExists(t, filepath.Join(saved, "original.txt"))
}

func TestTranslationHistoryRejectsMalformedManifest(t *testing.T) {
	valid := `{"complete":false,"sample_rate":0,"channels":0,"audio_bytes":0}`
	for name, manifest := range map[string]string{
		"trailing":   valid + `{}`,
		"duplicate":  `{"complete":false,"complete":true,"sample_rate":0,"channels":0,"audio_bytes":0}`,
		"missing":    `{"sample_rate":0,"channels":0,"audio_bytes":0}`,
		"null":       `{"complete":null,"sample_rate":0,"channels":0,"audio_bytes":0}`,
		"negative":   `{"complete":false,"sample_rate":0,"channels":0,"audio_bytes":-1}`,
		"fractional": `{"complete":false,"sample_rate":0,"channels":0,"audio_bytes":1.5}`,
		"oversize":   valid + strings.Repeat(" ", translationHistoryManifestLimit),
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			directory := translationHistoryFixture(t, folder, "translation-20261002-120000-12345", true, nil, map[string]string{"translation.txt": "retained"})
			require.NoError(t, os.WriteFile(filepath.Join(directory, "session.json"), []byte(manifest), 0600))
			listing, err := listTranslationHistory(t.Context(), folder)
			require.NoError(t, err)
			require.Empty(t, listing.Items)
			require.Equal(t, 1, listing.Malformed)
		})
	}
	t.Run("additive field", func(t *testing.T) {
		folder := t.TempDir()
		directory := translationHistoryFixture(t, folder, "translation-20261002-120000-12345", true, nil, map[string]string{"translation.txt": "retained"})
		manifest := strings.TrimSuffix(valid, "}") + `,"future":{"language":"fr"}}`
		require.NoError(t, os.WriteFile(filepath.Join(directory, "session.json"), []byte(manifest), 0600))
		listing, err := listTranslationHistory(t.Context(), folder)
		require.NoError(t, err)
		require.Len(t, listing.Items, 1)
	})
}

func TestTranslationHistoryKeepsCaptionsWithDamagedAudio(t *testing.T) {
	for _, kind := range []string{"missing", "header", "short", "oversize", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			folder := t.TempDir()
			directory := translationHistoryFixture(t, folder, "translation-20261002-120000-12345", false, []byte{1, 2, 3, 4}, map[string]string{"translation.txt": "useful partial"})
			path := filepath.Join(directory, "translation.wav")
			switch kind {
			case "missing":
				require.NoError(t, os.Remove(path))
			case "header":
				require.NoError(t, os.WriteFile(path, bytes.Repeat([]byte{1}, 48), 0600))
			case "short":
				require.NoError(t, os.Truncate(path, 47))
			case "oversize":
				require.NoError(t, os.Truncate(path, 49))
			case "symlink":
				if runtime.GOOS == "windows" {
					t.Skip("symlink creation requires platform-specific privileges")
				}
				require.NoError(t, os.Remove(path))
				require.NoError(t, os.Symlink(filepath.Join(directory, "translation.txt"), path))
			}
			listing, err := listTranslationHistory(t.Context(), folder)
			require.NoError(t, err)
			require.Len(t, listing.Items, 1)
			require.False(t, listing.Items[0].AudioAvailable)
			require.NotEmpty(t, listing.Items[0].Warning)
			recording, err := openTranslationHistory(t.Context(), folder, listing.Items[0])
			require.NoError(t, err)
			defer recording.Close()
			_, err = recording.PCM()
			require.Error(t, err)
			reader, err := recording.Reader("translation.txt")
			require.NoError(t, err)
			data, err := io.ReadAll(reader)
			require.NoError(t, err)
			require.Equal(t, "useful partial", string(data))
		})
	}
}

func TestTranslationHistoryRejectsReplacementAndPinsOpenedFiles(t *testing.T) {
	folder := t.TempDir()
	name := "translation-20261002-120000-12345"
	directory := translationHistoryFixture(t, folder, name, true, nil, map[string]string{"translation.txt": "original bytes"})
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	recording, err := openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, recording.Close()) })
	path := filepath.Join(directory, "translation.txt")
	require.NoError(t, os.Rename(path, path+".old"))
	require.NoError(t, os.WriteFile(path, []byte("replacement bytes"), 0600))
	_, err = openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.ErrorIs(t, err, errTranslationHistoryChanged)
	reader, err := recording.Reader("translation.txt")
	require.NoError(t, err)
	data, err := io.ReadAll(reader)
	require.NoError(t, err)
	require.Equal(t, "original bytes", string(data))
	require.NoError(t, os.WriteFile(path+".old", []byte("changed in place"), 0600))
	reader, err = recording.Reader("translation.txt")
	require.NoError(t, err)
	_, err = io.ReadAll(reader)
	require.ErrorIs(t, err, errTranslationHistoryChanged)
	require.NoError(t, recording.Close())
	require.NoError(t, os.Rename(directory, directory+".old"))
	translationHistoryFixture(t, folder, name, true, nil, map[string]string{"translation.txt": "new directory"})
	_, err = openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.ErrorIs(t, err, errTranslationHistoryChanged)
}

func TestTranslationHistoryNeverCreatesFoldersAndHonorsCancellation(t *testing.T) {
	_, err := listTranslationHistory(t.Context(), "")
	require.Error(t, err)
	folder := filepath.Join(t.TempDir(), "absent")
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Empty(t, listing.Items)
	require.NoDirExists(t, folder)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = listTranslationHistory(ctx, folder)
	require.ErrorIs(t, err, context.Canceled)
	_, err = openTranslationHistory(ctx, folder, translationHistoryItem{})
	require.ErrorIs(t, err, context.Canceled)
	for _, name := range []string{"../translation-20261002-120000-12345", "translation-20261002-120000-x\x1b", "translation-20261002-120000-x/other"} {
		_, err := openTranslationHistory(t.Context(), folder, translationHistoryItem{ID: name})
		require.Error(t, err)
	}
}

func TestTranslationHistorySelectsNonemptyOriginalAndKeepsAudioOnly(t *testing.T) {
	folder := t.TempDir()
	translationHistoryFixture(t, folder, "translation-20261002-120000-12345", false, nil, map[string]string{"translation.txt": "", "original.txt": "source only"})
	translationHistoryFixture(t, folder, "translation-20261001-120000-12345", true, []byte{1, 2}, nil)
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Len(t, listing.Items, 2)
	require.Zero(t, listing.Malformed)
	require.True(t, listing.Items[0].HasOriginal)
	require.False(t, listing.Items[0].HasTranslation)
	require.Equal(t, "source only", listing.Items[0].Preview)
	require.True(t, listing.Items[1].AudioAvailable)
	require.False(t, listing.Items[1].HasOriginal)
	require.False(t, listing.Items[1].HasTranslation)
	recording, err := openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.NoError(t, err)
	defer recording.Close()
	empty, err := recording.Reader("translation.txt")
	require.NoError(t, err)
	require.Zero(t, empty.Size())
}

func TestTranslationHistoryRejectsSymlinkDirectoryAndManifest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires platform-specific privileges")
	}
	folder := t.TempDir()
	directory := translationHistoryFixture(t, folder, "translation-20261002-120000-12345", true, nil, map[string]string{"translation.txt": "source"})
	require.NoError(t, os.Symlink(directory, filepath.Join(folder, "translation-20261003-120000-12345")))
	manifest := filepath.Join(directory, "session.json")
	require.NoError(t, os.Rename(manifest, manifest+".real"))
	require.NoError(t, os.Symlink(manifest+".real", manifest))
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Empty(t, listing.Items)
	require.Equal(t, 2, listing.Malformed)
}

func TestTranslationHistoryRejectsFIFOWithoutWaiting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix named pipe fixture")
	}
	mkfifo, err := exec.LookPath("mkfifo")
	if err != nil {
		t.Skip("mkfifo is unavailable")
	}
	for _, artifact := range []string{"session.json", "translation.wav", "original.txt"} {
		t.Run(artifact, func(t *testing.T) {
			folder := t.TempDir()
			directory := translationHistoryFixture(t, folder, "translation-20261002-120000-12345", true, []byte{1, 2}, map[string]string{"translation.txt": "kept"})
			path := filepath.Join(directory, artifact)
			if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
				require.NoError(t, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			require.NoError(t, exec.CommandContext(ctx, mkfifo, path).Run())
			done := make(chan error, 1)
			go func() {
				listing, err := listTranslationHistory(ctx, folder)
				if err == nil && artifact == "session.json" && len(listing.Items) != 0 {
					err = errors.New("History accepted a pipe manifest")
				}
				if err == nil && artifact != "session.json" && len(listing.Items) != 1 {
					err = errors.New("History lost readable captions")
				}
				done <- err
			}()
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-ctx.Done():
				t.Fatal("History waited for a pipe writer")
			}
		})
	}
}

func TestTranslationHistoryListsEveryBatchWithoutReadingAudio(t *testing.T) {
	folder := t.TempDir()
	for i := range 130 {
		translationHistoryFixture(t, folder, fmt.Sprintf("translation-20261002-120000-%06d", i), true, nil, map[string]string{"translation.txt": "text"})
	}
	listing, err := listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Len(t, listing.Items, 130)
	require.Zero(t, listing.Malformed)
	const size int64 = 64 * 1024 * 1024
	directory := translationHistoryFixture(t, folder, "translation-20261003-120000-12345", true, []byte{1, 2}, nil)
	header, err := terminalTranslationWAVHeader(size, 24000, 1)
	require.NoError(t, err)
	file, err := os.OpenFile(filepath.Join(directory, "translation.wav"), os.O_WRONLY|os.O_TRUNC, 0600)
	require.NoError(t, err)
	_, err = file.Write(header)
	require.NoError(t, err)
	require.NoError(t, file.Truncate(size+44))
	require.NoError(t, file.Close())
	manifest := fmt.Sprintf(`{"complete":true,"sample_rate":24000,"channels":1,"audio_bytes":%d}`, size)
	require.NoError(t, os.WriteFile(filepath.Join(directory, "session.json"), []byte(manifest), 0600))
	listing, err = listTranslationHistory(t.Context(), folder)
	require.NoError(t, err)
	require.Len(t, listing.Items, 131)
	recording, err := openTranslationHistory(t.Context(), folder, listing.Items[0])
	require.NoError(t, err)
	defer recording.Close()
	reader, err := recording.PCM()
	require.NoError(t, err)
	require.Equal(t, size, reader.Size())
	end := make([]byte, 2)
	_, err = reader.ReadAt(end, size-2)
	require.NoError(t, err)
	require.Equal(t, []byte{0, 0}, end)
}
