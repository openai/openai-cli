package schema

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/output"
)

// Probe private creation and hard links before the paid request. Never
// write model output to the file exposed while the request was in flight.
func withDestination(ctx context.Context, path string, generate func() ([]byte, error)) error {
	return generateFile(ctx, path, generate, (*os.Root).Link)
}

func generateFile(ctx context.Context, path string, generate func() ([]byte, error), link func(*os.Root, string, string) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, name := filepath.Split(path)
	if path == "-" || !utf8.ValidString(path) || strings.TrimSpace(name) == "" || !filepath.IsLocal(name) || name == "." {
		return problem("Choose a new filename for --output. Standard output is unavailable.")
	}
	if dir == "" {
		dir = "."
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return problem("Choose an existing, writable directory for --output.")
	}
	var probe, stage *schemaStage
	var data []byte
	var attempted, published bool
	defer func() {
		// Check the caller's path after removing the staging link. Some
		// filesystems do not retain the destination after unlinking a peer.
		probeOK, stageOK := probe.cleanup(), stage.cleanup()
		verified := published && stage.matches(name, data) && sameEntry(path, stage.owned)
		clean := root.Close() == nil && probeOK && stageOK
		switch {
		case published && !verified && !clean:
			err = fileOutcome("Cannot verify the saved schema or finish cleanup. Inspect the output directory before generating again.", err)
		case published && !verified:
			err = fileOutcome("Cannot verify the saved schema. Inspect the output directory before generating again.", err)
		case published && !clean:
			err = fileOutcome("The schema was saved, but cleanup failed. Inspect the output directory before generating again.", err)
		case attempted && !clean:
			err = fileOutcome("Cannot confirm the save or finish cleanup. Inspect the output directory before generating again.", err)
		case !clean:
			err = fileOutcome("No schema was published. Cleanup failed. Inspect the output directory for temporary files.", err)
		}
	}()
	parent, err := root.Stat(".")
	if err != nil {
		return problem("Cannot inspect the --output directory. Check its permissions.")
	}
	if _, err := root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return problem("The --output path exists or cannot be checked. Choose a new filename.")
	}
	available := func() bool {
		current, parentErr := os.Stat(dir)
		_, nameErr := root.Lstat(name)
		return parentErr == nil && os.SameFile(parent, current) && errors.Is(nameErr, os.ErrNotExist)
	}
	probe, err = prepareStage(root, nil)
	if err != nil {
		return err
	}
	peer := ".openai-schema-" + rand.Text()
	if link(root, probe.name, peer) != nil {
		// A failed link operation can still have created the peer.
		if _, statErr := root.Lstat(peer); !errors.Is(statErr, os.ErrNotExist) && !probe.remove(peer) {
			return fileOutcome("No request was sent. Cannot verify test link cleanup. Inspect the output directory.", nil)
		}
		return problem("Cannot create hard links. Check filesystem support, permissions and free space in the output directory. No request was sent.")
	}
	if !probe.remove(peer) {
		return fileOutcome("No request was sent. Cannot remove the test link safely. Inspect the output directory.", nil)
	}
	if !probe.matches(probe.name, nil) || !available() {
		return problem("Cannot verify private file creation. Choose another --output directory. No request was sent.")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err = generate()
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxSchemaBytes {
		return problem("The schema must contain 1 to 262144 bytes.")
	}
	if !probe.matches(probe.name, nil) || !available() {
		return problem("The output path or temporary file changed during generation. No schema was saved.")
	}
	if !probe.cleanup() {
		return fileOutcome("No schema was published. Cannot safely remove the test file. Inspect the output directory.", nil)
	}
	probe = nil
	stage, err = prepareStage(root, data)
	if err != nil {
		return err
	}
	if !stage.matches(stage.name, data) || !available() {
		return problem("The output path or temporary file changed before publication. No schema was saved.")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Link refuses an existing destination. The checks around it cannot
	// prevent other writers from changing names between filesystem calls.
	attempted = true
	if link(root, stage.name, name) != nil {
		if current, statErr := root.Lstat(name); statErr == nil && !os.SameFile(stage.owned, current) {
			return problem("Another file occupies --output. The CLI did not replace it.")
		}
		return fileOutcome("Cannot confirm the schema save. Inspect the output directory before generating again.", nil)
	}
	published = true
	return nil
}

type schemaStage struct {
	root       *os.Root
	name       string
	file       *os.File
	owned      os.FileInfo
	protection string
}

func prepareStage(root *os.Root, data []byte) (*schemaStage, error) {
	s := &schemaStage{root: root, name: ".openai-schema-" + rand.Text()}
	file, err := output.CreatePrivateDownloadFile(root, s.name)
	if err != nil {
		return nil, problem("Cannot prepare a private file. Check the --output directory permissions and free space.")
	}
	s.file = file
	s.owned, err = file.Stat()
	if err != nil || file.Chmod(0o600) != nil {
		return s, problem("Cannot set private file permissions. Choose another --output directory.")
	}
	s.protection = fileProtection(file)
	if s.protection == "" || !s.matches(s.name, nil) {
		return s, problem("Cannot verify private file permissions. Choose another --output directory.")
	}
	if len(data) == 0 {
		return s, nil
	}
	n, writeErr := file.Write(data)
	if writeErr != nil || n != len(data) || file.Sync() != nil {
		return s, problem("Cannot finish the schema file. Check the --output directory and free space.")
	}
	return s, nil
}

func sameEntry(path string, owned os.FileInfo) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && os.SameFile(owned, info)
}

func (s *schemaStage) matches(name string, data []byte) bool {
	info, err := s.root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(s.owned, info) {
		return false
	}
	file := s.file
	if file == nil {
		file, err = s.root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return false
		}
		defer file.Close()
	}
	opened, err := file.Stat()
	if err != nil || !os.SameFile(s.owned, opened) || opened.Size() != int64(len(data)) || fileProtection(file) != s.protection {
		return false
	}
	got, err := io.ReadAll(io.NewSectionReader(file, 0, int64(len(data))+1))
	return err == nil && bytes.Equal(got, data)
}

func (s *schemaStage) remove(name string) bool {
	current, err := s.root.Lstat(name)
	return err == nil && s.owned != nil && os.SameFile(s.owned, current) && s.root.Remove(name) == nil
}

func (s *schemaStage) cleanup() bool {
	if s == nil || s.file == nil {
		return true
	}
	// Keep the descriptor open during the identity check. A removed inode
	// cannot be reused for a replacement while the original is still open.
	removed := s.remove(s.name)
	closed := s.file.Close() == nil
	s.file = nil
	return removed && closed
}

func readSchema(ctx context.Context, path string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	invalid := problem("Choose a readable, regular schema file. Symlinks, devices and stdin are unsupported.")
	if strings.TrimSpace(path) == "" || path == "-" || !utf8.ValidString(path) {
		return nil, invalid
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, invalid
	}
	// A FIFO swapped in after Lstat must not block the check.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, invalid
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) {
		return nil, invalid
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSchemaBytes+1))
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(data) > maxSchemaBytes {
		return nil, problem("The schema exceeds 256 KiB. Choose a smaller file.")
	}
	if err != nil || int64(len(data)) != opened.Size() {
		return nil, problem("Cannot read the complete schema. Check file permissions and concurrent changes.")
	}
	return data, nil
}
