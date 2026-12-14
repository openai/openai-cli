package audio

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// This bounds only the small local export manifest, never audio or transcripts.
const translationHistoryManifestLimit = 16 * 1024

var errTranslationHistoryChanged = errors.New("the saved translation changed. Refresh History before opening it")

type translationHistoryItem struct {
	ID                                          string
	Created                                     time.Time
	Complete                                    bool
	AudioBytes                                  int64
	SampleRate, Channels                        int
	HasOriginal, HasTranslation, AudioAvailable bool
	Preview                                     string
	Warning                                     string
	parent, directory, manifest                 os.FileInfo
	artifacts                                   map[string]os.FileInfo
}

type translationHistoryList struct {
	Directory string
	Items     []translationHistoryItem
	Malformed int
}

// History owns only open descriptors. Closing it never removes an export.
type translationHistoryRecording struct {
	Item   translationHistoryItem
	files  map[string]*translationHistoryFile
	once   sync.Once
	closed atomic.Bool
	err    error
}

type translationHistoryFile struct {
	ctx  context.Context
	file *os.File
	info os.FileInfo
}

func translationHistoryName(name string) (time.Time, bool) {
	const prefix = "translation-"
	if !strings.HasPrefix(name, prefix) {
		return time.Time{}, false
	}
	stamp := strings.TrimPrefix(name, prefix)
	if len(stamp) <= 16 || stamp[15] != '-' {
		return time.Time{}, false
	}
	created, err := time.ParseInLocation("20060102-150405", stamp[:15], time.Local)
	if err != nil {
		return time.Time{}, false
	}
	// MkdirTemp uses decimal suffixes; the Windows exporter uses rand.Text.
	for _, ch := range stamp[16:] {
		if !(ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z') {
			return time.Time{}, false
		}
	}
	return created, true
}

func listTranslationHistory(ctx context.Context, folder string) (listing translationHistoryList, err error) {
	if err = ctx.Err(); err != nil {
		return listing, err
	}
	listing.Directory, err = audioExpandSaveHome(folder)
	if err != nil {
		return listing, err
	}
	if listing.Directory == "" {
		return listing, errors.New("choose a Save folder before opening translation History")
	}
	listing.Directory = filepath.Clean(listing.Directory)
	root, err := os.OpenRoot(listing.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return listing, nil
	}
	if err != nil {
		return listing, err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	parent, err := root.Stat(".")
	if err != nil {
		return listing, err
	}
	entries, err := root.Open(".")
	if err != nil {
		return listing, err
	}
	defer func() { err = errors.Join(err, entries.Close()) }()
	for {
		if err = ctx.Err(); err != nil {
			return listing, err
		}
		batch, readErr := entries.ReadDir(128)
		for _, entry := range batch {
			if err = ctx.Err(); err != nil {
				return listing, err
			}
			if _, valid := translationHistoryName(entry.Name()); !valid {
				continue
			}
			recording, openErr := readTranslationHistory(ctx, root, parent, entry.Name(), nil)
			if openErr != nil {
				if ctx.Err() != nil {
					return listing, ctx.Err()
				}
				listing.Malformed++
				continue
			}
			listing.Items = append(listing.Items, recording.Item)
			if closeErr := recording.Close(); closeErr != nil {
				return listing, closeErr
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return listing, readErr
		}
	}
	slices.SortFunc(listing.Items, func(a, b translationHistoryItem) int {
		if order := b.Created.Compare(a.Created); order != 0 {
			return order
		}
		return strings.Compare(b.ID, a.ID)
	})
	return listing, nil
}

func openTranslationHistory(ctx context.Context, folder string, item translationHistoryItem) (recording *translationHistoryRecording, err error) {
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if _, valid := translationHistoryName(item.ID); !valid || item.parent == nil || item.directory == nil {
		return nil, errTranslationHistoryChanged
	}
	folder, err = audioExpandSaveHome(folder)
	if err != nil {
		return nil, err
	}
	if folder == "" {
		return nil, errors.New("choose a Save folder before opening translation History")
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, root.Close())
		if err != nil && recording != nil {
			err = errors.Join(err, recording.Close())
			recording = nil
		}
	}()
	parent, err := root.Stat(".")
	if err != nil || !os.SameFile(parent, item.parent) {
		return nil, errors.Join(err, errTranslationHistoryChanged)
	}
	return readTranslationHistory(ctx, root, parent, item.ID, &item)
}

func readTranslationHistory(ctx context.Context, parent *os.Root, parentInfo os.FileInfo, name string, expected *translationHistoryItem) (recording *translationHistoryRecording, err error) {
	created, valid := translationHistoryName(name)
	if !valid {
		return nil, errTranslationHistoryChanged
	}
	info, err := parent.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.Join(err, errors.New("the saved translation is not a regular directory"))
	}
	if expected != nil && !os.SameFile(info, expected.directory) {
		return nil, errTranslationHistoryChanged
	}
	directory, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, directory.Close())
		if err != nil && recording != nil {
			err = errors.Join(err, recording.Close())
			recording = nil
		}
	}()
	actual, err := directory.Stat(".")
	current, currentErr := parent.Lstat(name)
	if err != nil || currentErr != nil || !os.SameFile(info, actual) || !os.SameFile(info, current) || !current.IsDir() {
		return nil, errors.Join(err, currentErr, errTranslationHistoryChanged)
	}
	recording = &translationHistoryRecording{files: make(map[string]*translationHistoryFile)}
	manifest, err := openTranslationHistoryFile(ctx, directory, "session.json")
	if err != nil {
		return recording, err
	}
	defer func() { err = errors.Join(err, manifest.file.Close()) }()
	if expected != nil && !sameTranslationHistoryFile(manifest.info, expected.manifest) {
		return recording, errTranslationHistoryChanged
	}
	item, err := readTranslationHistoryManifest(manifest)
	if err != nil {
		return recording, err
	}
	item.ID, item.Created = name, created
	item.parent, item.directory, item.manifest = parentInfo, actual, manifest.info
	item.artifacts = make(map[string]os.FileInfo)
	var warnings []string
	for _, artifact := range []string{"original.txt", "translation.txt", "translation.wav"} {
		if err = ctx.Err(); err != nil {
			return recording, err
		}
		file, fileErr := openTranslationHistoryFile(ctx, directory, artifact)
		if fileErr != nil {
			if expected != nil && expected.artifacts[artifact] != nil {
				return recording, errors.Join(fileErr, errTranslationHistoryChanged)
			}
			if !errors.Is(fileErr, os.ErrNotExist) {
				warnings = append(warnings, "A saved file is unavailable.")
			}
			continue
		}
		recording.files[artifact] = file
		item.artifacts[artifact] = file.info
		if expected != nil && !sameTranslationHistoryFile(file.info, expected.artifacts[artifact]) {
			return recording, errTranslationHistoryChanged
		}
		switch artifact {
		case "original.txt":
			item.HasOriginal = file.info.Size() > 0
		case "translation.txt":
			item.HasTranslation = file.info.Size() > 0
		case "translation.wav":
			if item.AudioBytes > 0 {
				header, headerErr := terminalTranslationWAVHeader(item.AudioBytes, item.SampleRate, item.Channels)
				if headerErr == nil && file.info.Size() == int64(len(header))+item.AudioBytes {
					actualHeader := make([]byte, len(header))
					_, headerErr = file.ReadAt(actualHeader, 0)
					item.AudioAvailable = headerErr == nil && bytes.Equal(header, actualHeader)
				}
			}
		}
	}
	if err = ctx.Err(); err != nil {
		return recording, err
	}
	if item.AudioBytes > 0 && !item.AudioAvailable {
		warnings = append(warnings, "Saved audio is unavailable. Readable captions remain accessible.")
	}
	if !item.AudioAvailable && !item.HasOriginal && !item.HasTranslation {
		return recording, errors.New("the saved translation has no readable artifacts")
	}
	item.Preview = translationHistoryPreview(recording.files)
	if err = ctx.Err(); err != nil {
		return recording, err
	}
	item.Warning = strings.Join(warnings, " ")
	recording.Item = item
	return recording, nil
}

func translationHistoryPreview(files map[string]*translationHistoryFile) string {
	var buffer [256]byte
	for _, name := range []string{"translation.txt", "original.txt"} {
		file := files[name]
		if file == nil {
			continue
		}
		n, err := file.ReadAt(buffer[:min(int64(len(buffer)), file.info.Size())], 0)
		if err != nil && !errors.Is(err, io.EOF) {
			continue
		}
		preview := string(buffer[:n])
		if strings.TrimSpace(preview) != "" {
			return preview
		}
	}
	return ""
}

func openTranslationHistoryFile(ctx context.Context, root *os.Root, name string) (*translationHistoryFile, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("the saved translation contains a nonregular file")
	}
	file, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	after, statErr := file.Stat()
	current, currentErr := root.Lstat(name)
	if statErr != nil || currentErr != nil || !sameTranslationHistoryFile(before, after) || !sameTranslationHistoryFile(after, current) {
		return nil, errors.Join(statErr, currentErr, errTranslationHistoryChanged, file.Close())
	}
	return &translationHistoryFile{ctx: ctx, file: file, info: after}, nil
}

func sameTranslationHistoryFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (file *translationHistoryFile) ReadAt(data []byte, offset int64) (int, error) {
	if err := file.ctx.Err(); err != nil {
		return 0, err
	}
	before, err := file.file.Stat()
	if err != nil || !sameTranslationHistoryFile(before, file.info) {
		return 0, errors.Join(err, errTranslationHistoryChanged)
	}
	n, readErr := file.file.ReadAt(data, offset)
	after, err := file.file.Stat()
	if err != nil || !sameTranslationHistoryFile(after, file.info) {
		return 0, errors.Join(err, errTranslationHistoryChanged)
	}
	return n, errors.Join(readErr, file.ctx.Err())
}

func readTranslationHistoryManifest(file *translationHistoryFile) (item translationHistoryItem, err error) {
	if file.info.Size() <= 0 || file.info.Size() > translationHistoryManifestLimit {
		return item, errors.New("the saved translation manifest is invalid")
	}
	decoder := json.NewDecoder(io.NewSectionReader(file, 0, file.info.Size()))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return item, errors.New("the saved translation manifest is invalid")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return item, err
		}
		name, ok := key.(string)
		if !ok || fields[name] != nil {
			return item, errors.New("the saved translation manifest contains duplicate fields")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return item, err
		}
		fields[name] = value
	}
	if _, err := decoder.Token(); err != nil {
		return item, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return item, errors.New("the saved translation manifest contains trailing data")
	}
	for _, field := range []struct {
		name string
		into any
	}{{"complete", &item.Complete}, {"sample_rate", &item.SampleRate}, {"channels", &item.Channels}, {"audio_bytes", &item.AudioBytes}} {
		value := fields[field.name]
		if value == nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) || json.Unmarshal(value, field.into) != nil {
			return item, errors.New("the saved translation manifest has invalid recording metadata")
		}
	}
	if item.AudioBytes < 0 || item.SampleRate < 0 || item.Channels < 0 {
		return item, errors.New("the saved translation manifest has invalid recording metadata")
	}
	return item, nil
}

func (recording *translationHistoryRecording) Reader(name string) (*io.SectionReader, error) {
	if recording.closed.Load() {
		return nil, os.ErrClosed
	}
	switch name {
	case "original.txt", "translation.txt", "translation.wav":
	default:
		return nil, errors.New("the requested saved translation file is unavailable")
	}
	if name == "translation.wav" && !recording.Item.AudioAvailable {
		return nil, errors.New("the saved translation audio is unavailable")
	}
	file := recording.files[name]
	if file == nil {
		return io.NewSectionReader(bytes.NewReader(nil), 0, 0), nil
	}
	return io.NewSectionReader(file, 0, file.info.Size()), nil
}

func (recording *translationHistoryRecording) PCM() (*io.SectionReader, error) {
	wave, err := recording.Reader("translation.wav")
	if err != nil {
		return nil, err
	}
	return io.NewSectionReader(wave, 44, recording.Item.AudioBytes), nil
}

func (recording *translationHistoryRecording) Close() error {
	recording.once.Do(func() {
		recording.closed.Store(true)
		for _, file := range recording.files {
			recording.err = errors.Join(recording.err, file.file.Close())
		}
	})
	return recording.err
}
