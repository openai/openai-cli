package images

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/privatefile"
	"github.com/openai/openai-cli/internal/request"

	"github.com/urfave/cli/v3"
)

// History holds references to the user's files. Removing a record never removes an image.
type imageHistoryFile struct {
	Path          string `json:"path"`
	PathBytes     string `json:"path_bytes,omitempty"`
	SHA256        string `json:"sha256"`
	RevisedPrompt string `json:"revised_prompt,omitempty"`
}
type imageHistoryEntry struct {
	Version          int                        `json:"version"`
	ID               string                     `json:"id"`
	Created          time.Time                  `json:"created_at"`
	Operation        string                     `json:"operation"`
	Request          map[string]json.RawMessage `json:"request"`
	Files            []imageHistoryFile         `json:"files"`
	Usage            json.RawMessage            `json:"usage,omitempty"`
	IncompleteRecipe bool                       `json:"incomplete_recipe,omitempty"`
}
type imageHistoryStore struct {
	parent string
	scope  string
}

func imageHistoryFor(command *cli.Command) (imageHistoryStore, error) {
	if command == nil {
		return imageHistoryStore{}, errors.New("image history requires a command context")
	}
	directory, err := os.UserConfigDir()
	if err != nil {
		return imageHistoryStore{}, err
	}
	root := command.Root()
	value := func(flag, env string) string {
		if root.IsSet(flag) {
			return root.String(flag)
		}
		return os.Getenv(env)
	}
	// The request client applies a base URL override only when it is nonempty.
	base := root.String("base-url")
	if base == "" {
		base = os.Getenv("OPENAI_BASE_URL")
	}
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	organization := value("organization", "OPENAI_ORG_ID")
	project := value("project", "OPENAI_PROJECT_ID")
	// Preserve the scope of existing histories. Include saved fields only when they select this request.
	if selection, ok := request.ConfiguredProjectContext(root); ok {
		if strings.HasPrefix(selection.Organization.Source, "profile:") {
			organization = selection.Organization.Value
		}
		if strings.HasPrefix(selection.Project.Source, "profile:") {
			project = selection.Project.Value
		}
	}
	// Do not write credentials, headers, endpoint URLs or project IDs into metadata.
	// Without an explicit project, a rotated key starts a new local scope.
	fallback := ""
	if project == "" {
		fallback = value("api-key", "OPENAI_API_KEY")
	}
	scope, _ := json.Marshal([]any{strings.TrimRight(base, "/"), organization, project, fallback, root.StringSlice("header"), os.Getenv("OPENAI_CUSTOM_HEADERS")})
	digest := sha256.Sum256(scope)
	return imageHistoryStore{filepath.Join(directory, "openai"), hex.EncodeToString(digest[:])}, nil
}

func (s imageHistoryStore) open(create bool) (*os.Root, error) {
	parent, _, err := openImagePickerStateParent(filepath.Join(s.parent, "image-history"), create)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"image-history", s.scope} {
		if create {
			err = privatefile.Mkdir(parent, name)
			if err != nil && !errors.Is(err, os.ErrExist) {
				parent.Close()
				return nil, err
			}
		}
		info, err := parent.Lstat(name)
		if err != nil {
			parent.Close()
			return nil, err
		}
		if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
			parent.Close()
			return nil, errors.New("image history requires a private directory")
		}
		child, err := parent.OpenRoot(name)
		parent.Close()
		if err != nil {
			return nil, err
		}
		actual, err := child.Stat(".")
		if err != nil || !os.SameFile(actual, info) {
			child.Close()
			return nil, errImagePickerStateChanged
		}
		if err := privatefile.CheckRoot(child); err != nil {
			return nil, errors.Join(err, child.Close())
		}
		parent = child
	}
	return parent, nil
}
func imageHistoryID(value string) bool {
	_, err := hex.DecodeString(value)
	return len(value) == 32 && err == nil && value == strings.ToLower(value)
}
func (s imageHistoryStore) record(ctx context.Context, e imageHistoryEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := s.open(true)
	if err != nil {
		return err
	}
	defer root.Close()
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return err
	}
	e.ID = hex.EncodeToString(id[:])
	e.Created = time.Now().UTC()
	e.Version = 1
	tmp := "." + e.ID
	f, err := privatefile.Create(root, tmp)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	e.Files = append([]imageHistoryFile(nil), e.Files...)
	for i, reference := range e.Files {
		if !utf8.ValidString(reference.Path) {
			e.Files[i].PathBytes = base64.StdEncoding.EncodeToString([]byte(reference.Path))
		}
	}
	writeErr := json.NewEncoder(f).Encode(e)
	if err = errors.Join(writeErr, f.Close(), ctx.Err()); err != nil {
		return err
	}
	if err = root.Rename(tmp, e.ID+".json"); err != nil {
		return err
	}
	// Repeated saves must not reread every older prompt. Check retention at
	// most once a day here. Listing history always filters and prunes by age.
	const marker = ".retention"
	if markerFile, err := openImageHistoryFile(root, marker); err == nil {
		info, statErr := markerFile.Stat()
		if closeErr := markerFile.Close(); closeErr != nil {
			return closeErr
		}
		if statErr == nil && e.Created.Sub(info.ModTime()) < 24*time.Hour {
			return nil
		}
	}
	if _, err = s.list(ctx, true); err != nil {
		return err
	}
	mark := ".retention-" + e.ID
	f, err = privatefile.Create(root, mark)
	if err != nil {
		return err
	}
	defer root.Remove(mark)
	if err = f.Close(); err != nil {
		return err
	}
	return root.Rename(mark, marker)
}

func openImageHistoryFile(root *os.Root, name string) (*os.File, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !privateImagePickerState(info) {
		return nil, errors.New("invalid image history file")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, errors.Join(errImagePickerStateChanged, f.Close())
	}
	if err := privatefile.Check(f); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

func readImageHistoryFile(root *os.Root, id string) (imageHistoryEntry, error) {
	var e imageHistoryEntry
	if !imageHistoryID(id) {
		return e, errors.New("invalid image history ID")
	}
	name := id + ".json"
	f, err := openImageHistoryFile(root, name)
	if err != nil {
		return e, err
	}
	defer f.Close()
	decoder := json.NewDecoder(f)
	if err := decoder.Decode(&e); err != nil {
		return e, errors.New("could not read image history record")
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF || e.Version != 1 || e.ID != id || e.Created.IsZero() || len(e.Files) == 0 {
		return e, errors.New("invalid image history record")
	}
	for i := range e.Files {
		file := &e.Files[i]
		if file.PathBytes != "" {
			raw, err := base64.StdEncoding.DecodeString(file.PathBytes)
			if err != nil {
				return e, errors.New("invalid saved image path")
			}
			file.Path = string(raw)
		}
		hash, err := hex.DecodeString(file.SHA256)
		if !filepath.IsAbs(file.Path) || err != nil || len(hash) != sha256.Size {
			return e, errors.New("invalid saved image reference")
		}
	}
	return e, nil
}
func (s imageHistoryStore) list(ctx context.Context, prune bool) ([]imageHistoryEntry, error) {
	entries := []imageHistoryEntry{}
	root, err := s.open(false)
	if errors.Is(err, os.ErrNotExist) {
		return entries, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().AddDate(0, 0, -30)
	for _, item := range names {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id, ok := strings.CutSuffix(item.Name(), ".json")
		if !ok || !imageHistoryID(id) {
			continue
		}
		e, err := readImageHistoryFile(root, id)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if e.Created.Before(cutoff) {
			if prune {
				if err := root.Remove(item.Name()); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
			}
			continue
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Created.Equal(entries[j].Created) {
			return entries[i].ID < entries[j].ID
		}
		return entries[i].Created.After(entries[j].Created)
	})
	return entries, nil
}
func (s imageHistoryStore) remove(id string) error {
	if !imageHistoryID(id) {
		return errors.New("invalid image history ID")
	}
	root, err := s.open(false)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := readImageHistoryFile(root, id); err != nil {
		return err
	}
	return root.Remove(id + ".json")
}
func (s imageHistoryStore) clear(ctx context.Context, entries []imageHistoryEntry) error {
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.remove(e.ID); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
func (e imageHistoryEntry) variant(number int) (imageHistoryFile, error) {
	if number < 1 || number > len(e.Files) {
		return imageHistoryFile{}, fmt.Errorf("choose a variant from 1 to %d", len(e.Files))
	}
	return e.Files[number-1], nil
}
