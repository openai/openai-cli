package projectconfig

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"maps"
	"mime/multipart"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var errPath = errors.New("Use a regular local file under the source directory. Check paths, symlinks and glob matches.")
var component = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

func localPath(name string) bool {
	if !fs.ValidPath(name) || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !component.MatchString(part) || strings.HasSuffix(part, ".") {
			return false
		}
	}
	return true
}

func (s sources) stat(name string) (os.FileInfo, error) {
	if !localPath(name) || secret([]byte(name), s.secrets) {
		return nil, errPath
	}
	var info os.FileInfo
	var err error
	prefix := ""
	for part := range strings.SplitSeq(name, "/") {
		prefix = path.Join(prefix, part)
		info, err = s.root.Lstat(filepath.FromSlash(prefix))
		if err != nil || !(info.IsDir() || info.Mode().IsRegular()) {
			return nil, errPath
		}
	}
	return info, nil
}

func (s sources) read(name string) ([]byte, error) {
	return s.readFile(name, s.stat)
}

// An explicit CLI filename can contain spaces. Paths supplied by a manifest
// still pass the stricter component checks above.
func (s sources) selected(name string) ([]byte, error) {
	if filepath.Base(name) != name || !filepath.IsLocal(name) || secret([]byte(name), s.secrets) {
		return nil, errPath
	}
	return s.readFile(name, s.root.Lstat)
}

func (s sources) readFile(name string, stat func(string) (os.FileInfo, error)) ([]byte, error) {
	info, err := stat(name)
	if err != nil || !info.Mode().IsRegular() || !singleLink(info) {
		return nil, errPath
	}
	f, err := s.root.OpenFile(filepath.FromSlash(name), os.O_RDONLY|readFlags, 0)
	if err != nil {
		return nil, errPath
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !actual.Mode().IsRegular() {
		return nil, errPath
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, errPath
	}
	after, err := stat(name)
	if err != nil || !os.SameFile(info, after) || !singleLink(after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		return nil, errPath
	}
	if secret(data, s.secrets) {
		return nil, unsafeInput
	}
	if s.inputs != nil {
		// One plan input can supply multiple resources. All of them must
		// use the bytes represented by the single fingerprint for this path.
		sum := hash(data)
		if previous, seen := s.inputs[name]; seen && previous != sum {
			return nil, errors.New("A shared source file changed while reading the configuration. Check the files and try again.")
		}
		s.inputs[name] = sum
	}
	return data, nil
}

// Match only the final component. Never walk an untrusted tree or follow a
// directory link while expanding a wildcard.
func (s sources) expand(pattern string) ([]string, error) {
	if !fs.ValidPath(pattern) || strings.Contains(pattern, "\\") {
		return nil, errPath
	}
	dir, base := path.Dir(pattern), path.Base(pattern)
	if dir != "." {
		info, err := s.stat(dir)
		if err != nil || !info.IsDir() {
			return nil, errPath
		}
	}
	entries, err := fs.ReadDir(s.root.FS(), dir)
	if err != nil {
		return nil, errPath
	}
	var matches []string
	for _, entry := range entries {
		ok, err := path.Match(base, entry.Name())
		if err != nil {
			return nil, errPath
		}
		if ok {
			p := path.Join(dir, entry.Name())
			if _, err := s.stat(p); err != nil {
				return nil, err
			}
			matches = append(matches, p)
		}
	}
	if len(matches) == 0 {
		return nil, errPath
	}
	return matches, nil
}

func (s sources) skill(r *resource) error {
	if r.Bundle != "" {
		data, err := s.read(r.Bundle)
		if err != nil {
			return err
		}
		var b bundle
		if hash(data) != r.SHA256 || canonical(data, &b) != nil || !b.valid() {
			return errors.New("Check the bundle origin, revision and SHA-256 pin.")
		}
		r.origin = b.Repository + "@" + b.Revision + "/" + b.Directory
		r.content = b.Files
	} else {
		if !localPath(r.Directory) {
			return errPath
		}
		r.origin = r.Directory
		r.content = map[string][]byte{}
		for _, pattern := range append([]string{"SKILL.md"}, r.Files...) {
			if !fs.ValidPath(pattern) || pattern == "." {
				return errPath
			}
			matches, err := s.expand(r.Directory + "/" + pattern)
			if err != nil {
				return err
			}
			for _, match := range matches {
				relative := strings.TrimPrefix(match, r.Directory+"/")
				if _, ok := r.content[relative]; ok {
					return errors.New("A skill file occurs more than once. SKILL.md is automatic.")
				}
				data, err := s.read(match)
				if err != nil {
					return err
				}
				r.content[relative] = data
			}
		}
	}
	return validateSkill(r.content, s.secrets)
}

func validateSkill(files map[string][]byte, secrets []string) error {
	for name, data := range files {
		if !localPath(name) || secret([]byte(name), secrets) || secret(data, secrets) {
			return unsafeInput
		}
	}
	header, _, err := frontmatter(files["SKILL.md"])
	if err != nil {
		return errors.New("A skill directory requires SKILL.md with YAML frontmatter.")
	}
	var meta map[string]any
	if err := decodeSource(header, ".md", &meta, secrets); err != nil {
		return err
	}
	for _, key := range []string{"name", "description"} {
		v, ok := meta[key].(string)
		if !ok || strings.TrimSpace(v) == "" {
			return badSource
		}
	}
	for key := range meta {
		if sensitiveField(key) {
			return unsafeInput
		}
	}
	return nil
}

// Supply one archive in memory. Never unpack a bundle or submit a path for
// generic @file expansion. Use only bytes already bound into the preview.
func skillUpload(files map[string][]byte, version bool) ([]byte, string, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if version {
		if err := form.WriteField("default", "true"); err != nil {
			return nil, "", err
		}
	}
	part, err := form.CreateFormFile("files", "skill.zip")
	if err != nil {
		return nil, "", err
	}
	archive := zip.NewWriter(part)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		w, err := archive.Create(name)
		if err != nil {
			return nil, "", err
		}
		if _, err = w.Write(files[name]); err != nil {
			return nil, "", err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, "", err
	}
	if err := form.Close(); err != nil {
		return nil, "", err
	}
	return body.Bytes(), form.FormDataContentType(), nil
}

// Resolve an ambiguous skill upload only after checking the exact archived
// bytes. Compare in memory. An entry cannot expand beyond the reviewed file.
func sameSkill(body io.Reader, want map[string][]byte) bool {
	data, err := io.ReadAll(body)
	if err != nil {
		return false
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return false
	}
	seen := map[string]bool{}
	for _, file := range z.File {
		if file.FileInfo().IsDir() {
			continue
		}
		expected, ok := want[file.Name]
		if !ok || seen[file.Name] || !file.Mode().IsRegular() || file.UncompressedSize64 != uint64(len(expected)) {
			return false
		}
		r, err := file.Open()
		if err != nil {
			return false
		}
		got, err := io.ReadAll(io.LimitReader(r, int64(len(expected))+1))
		if r.Close() != nil || err != nil || !bytes.Equal(got, expected) {
			return false
		}
		seen[file.Name] = true
	}
	return len(seen) == len(want)
}
