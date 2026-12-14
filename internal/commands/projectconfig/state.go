package projectconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

type binding struct {
	Workspace    string `json:"workspace"`
	Endpoint     string `json:"endpoint"`
	Organization string `json:"organization"`
	Project      string `json:"project,omitempty"`
	Source       string `json:"source"`
}

type record struct {
	Protected bool     `json:"protected,omitempty"`
	Kind      string   `json:"kind"`
	ID        string   `json:"id"`
	Project   string   `json:"project,omitempty"`
	Ownership string   `json:"ownership"`
	Origin    string   `json:"origin,omitempty"`
	Version   string   `json:"version,omitempty"`
	Local     string   `json:"local_sha256"`
	Remote    string   `json:"remote_sha256"`
	Fields    []string `json:"fields"`
	Metadata  []string `json:"metadata_keys,omitempty"`
	Depends   []string `json:"depends_on,omitempty"`
}

type attempt struct {
	Key      string `json:"key"`
	ID       string `json:"id,omitempty"`
	Version  string `json:"version,omitempty"`
	Accepted bool   `json:"accepted,omitempty"`
}

type state struct {
	Version   int               `json:"version"`
	Target    binding           `json:"target"`
	Resources map[string]record `json:"resources"`
	Plan      string            `json:"plan,omitempty"`
	Next      int               `json:"next"`
	Pending   *attempt          `json:"pending,omitempty"`
	Serial    uint64            `json:"serial"`
}

var (
	errState  = errors.New("Cannot verify private configuration state. Check ownership, permissions and the original workspace target.")
	errLocked = errors.New("Another operation holds the workspace lock or the file system cannot lock it.")
	errSave   = errors.New("Cannot save configuration state. Inspect the last operation before resuming.")
	errOutput = errors.New("Choose a new, writable output file. Existing files are never overwritten.")
)

func encoded(v any) []byte {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic("non-JSON state")
	}
	return append(data, '\n')
}

// Machine artifacts must round-trip byte for byte. Reject ambiguous, unknown,
// duplicate or case-folded fields, trailing data and noncanonical edits.
func canonical(data []byte, v any) error {
	if json.Unmarshal(data, v) != nil || !bytes.Equal(encoded(v), data) {
		return errState
	}
	return nil
}

func writeNew(path string, data []byte) error {
	if path == "" || path == "-" {
		return errOutput
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errOutput
	}
	_, writeErr := f.Write(data)
	if errors.Join(writeErr, f.Sync(), f.Close()) != nil {
		return errOutput
	}
	return nil
}

// Keep identities outside the source checkout. Never load a repository's
// claimed ownership or a state path supplied by a configuration file.
type store struct {
	dir      string
	root     *os.Root
	lock     *os.File
	snapshot string
}

const stateName = "state.json"

func openStore(target binding) (*store, state, error) {
	var st state
	home, err := os.UserConfigDir()
	if err != nil || !filepath.IsAbs(home) || !workspaceName.MatchString(target.Workspace) {
		return nil, st, errState
	}
	dir := filepath.Join(home, "openai", "config", target.Workspace)
	if os.MkdirAll(dir, 0700) != nil {
		return nil, st, errState
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !private(info) {
		return nil, st, errState
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, st, errState
	}
	s := &store{dir: dir, root: root}
	s.lock, err = root.OpenFile("lock", os.O_RDWR|os.O_CREATE|readFlags, 0600)
	if err != nil || !s.valid() {
		s.close()
		return nil, st, errState
	}
	if lockFile(s.lock) != nil {
		s.close()
		return nil, st, errLocked
	}
	data, err := s.current()
	if err != nil {
		s.close()
		return nil, st, err
	}
	if data == nil {
		st = state{Version: 1, Target: target, Resources: map[string]record{}}
	} else if canonical(data, &st) != nil || st.Version != 1 || st.Target != target || st.Resources == nil || st.Next < 0 {
		s.close()
		return nil, state{}, errState
	}
	s.snapshot = hash(data)
	return s, st, nil
}

func (s *store) valid() bool {
	dir, err := s.root.Stat(".")
	if err != nil {
		return false
	}
	got, err := os.Lstat(s.dir)
	if err != nil || !os.SameFile(dir, got) || !private(got) {
		return false
	}
	locked, err := s.lock.Stat()
	if err != nil || !locked.Mode().IsRegular() || !private(locked) || !singleLink(locked) {
		return false
	}
	entry, err := s.root.Lstat("lock")
	return err == nil && os.SameFile(locked, entry)
}

func (s *store) current() ([]byte, error) {
	if !s.valid() {
		return nil, errState
	}
	info, err := s.root.Lstat(stateName)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || !private(info) || !singleLink(info) {
		return nil, errState
	}
	f, err := s.root.OpenFile(stateName, os.O_RDONLY|readFlags, 0)
	if err != nil {
		return nil, errState
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(actual, info) {
		return nil, errState
	}
	data, err := io.ReadAll(f)
	if err != nil || len(data) == 0 {
		return nil, errState
	}
	return data, nil
}

func (s *store) save(st *state) error {
	st.Serial++
	data := encoded(st)
	tmp := "state-" + rand.Text()
	f, err := s.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errSave
	}
	defer s.root.Remove(tmp)
	_, err = f.Write(data)
	info, statErr := f.Stat()
	if errors.Join(err, statErr, f.Sync(), f.Close()) != nil {
		return errSave
	}
	current, err := s.current()
	if err != nil || hash(current) != s.snapshot {
		return errSave
	}
	check, err := s.root.Lstat(tmp)
	if err != nil || !os.SameFile(info, check) || !private(check) || !singleLink(check) {
		return errSave
	}
	if s.root.Rename(tmp, stateName) != nil || syncDirectory(s.root) != nil {
		return errSave
	}
	s.snapshot = hash(data)
	return nil
}

func (s *store) close() {
	if s.lock != nil {
		_ = s.lock.Close()
		s.lock = nil
	}
	if s.root != nil {
		_ = s.root.Close()
		s.root = nil
	}
}
