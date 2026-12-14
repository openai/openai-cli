// Package projectconfig plans and applies explicitly managed OpenAI resources.
package projectconfig

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/request"
	"go.yaml.in/yaml/v3"
)

type manifest struct {
	Version      int                  `yaml:"version"`
	Workspace    string               `yaml:"workspace"`
	Organization string               `yaml:"organization"`
	Project      string               `yaml:"project"`
	Include      []string             `yaml:"include"`
	Resources    map[string]*resource `yaml:"resources"`
	order        []string
	fingerprint  string
	source       string
}

type resource struct {
	Kind       string         `yaml:"kind"`
	Ownership  string         `yaml:"ownership"`
	ID         string         `yaml:"id"`
	ProjectRef string         `yaml:"project_ref"`
	UserID     string         `yaml:"user_id"`
	Depends    []string       `yaml:"depends_on"`
	Fields     map[string]any `yaml:"fields"`
	Source     string         `yaml:"source"`
	Directory  string         `yaml:"directory"`
	Files      []string       `yaml:"files"`
	Bundle     string         `yaml:"bundle"`
	SHA256     string         `yaml:"sha256"`
	content    map[string][]byte
	origin     string
	digest     string
}

var (
	token         = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	workspaceName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)
	privateKey    = regexp.MustCompile(`(?i)(-----BEGIN [A-Z ]*PRIVATE KEY-----|\bBearer[ \t]+\S+|\b(?:gh[pousr]_|github_pat_)[A-Za-z0-9_]+|\b(?:OPENAI_API_KEY|OPENAI_ADMIN_KEY)\s*=)`)
	badSource     = errors.New("Use one valid UTF-8 JSON or YAML document with unique keys and no tags, aliases or anchors.")
	badReference  = errors.New("Check resource references for missing paths, wrong types or dependency cycles.")
	unsafeInput   = errors.New("Remove credentials, secret fields and private key material from configuration sources.")
)

func hash(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
func digest(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		panic("non-JSON configuration value")
	}
	return hash(data)
}

func secret(data []byte, secrets []string) bool {
	return privateKey.Match(data) || request.ContainsCredential(string(data), secrets)
}

// Inspect nodes before decoding. KnownFields alone permits merge keys, aliases,
// implicit conversion of numbers to strings and nulls in required fields.
func checkNode(n *yaml.Node, secrets []string) error {
	if n.Anchor != "" || n.Kind == yaml.AliasNode || n.Style&yaml.TaggedStyle != 0 {
		return badSource
	}
	switch n.Kind {
	case yaml.MappingNode:
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			k, v := n.Content[i], n.Content[i+1]
			if k.Tag != "!!str" || k.Value == "" || seen[k.Value] {
				return badSource
			}
			seen[k.Value] = true
			if v.Tag == "!!null" && !slices.Contains([]string{"name", "instructions", "metadata", "skills"}, k.Value) {
				return badSource
			}
			if v.Tag == "!!int" && k.Value != "version" {
				return badSource
			}
		}
	case yaml.SequenceNode:
		for _, child := range n.Content {
			if child.Tag != "!!str" {
				return badSource
			}
		}
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!str", "!!int", "!!null":
		default:
			return badSource
		}
		if secret([]byte(n.Value), secrets) {
			return unsafeInput
		}
	}
	for _, child := range n.Content {
		if err := checkNode(child, secrets); err != nil {
			return err
		}
	}
	return nil
}

func decodeSource(data []byte, ext string, out any, secrets []string) error {
	if !utf8.Valid(data) || ext == ".json" && !json.Valid(data) {
		return badSource
	}
	var node yaml.Node
	d := yaml.NewDecoder(bytes.NewReader(data))
	if d.Decode(&node) != nil || len(node.Content) != 1 || node.Content[0].Kind != yaml.MappingNode || d.Decode(new(yaml.Node)) != io.EOF {
		return badSource
	}
	if err := checkNode(&node, secrets); err != nil {
		return err
	}
	d = yaml.NewDecoder(bytes.NewReader(data))
	d.KnownFields(true)
	if d.Decode(out) != nil {
		return errors.New("Check configuration field names, types and required values.")
	}
	return nil
}

type sources struct {
	root    *os.Root
	secrets []string
	inputs  map[string]string
}

func loadManifest(file string, secrets []string) (*manifest, error) {
	abs, err := filepath.Abs(file)
	if file == "" || file == "-" || err != nil || secret([]byte(abs), secrets) {
		return nil, errors.New("Provide a local configuration file with --file.")
	}
	root, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return nil, errPath
	}
	defer root.Close()
	s := sources{root, secrets, map[string]string{}}
	name := filepath.Base(abs)
	data, err := s.selected(name)
	if err != nil {
		return nil, err
	}
	m := &manifest{source: abs}
	if err := decodeSource(data, path.Ext(name), m, secrets); err != nil {
		return nil, err
	}
	if m.Version != 1 || !workspaceName.MatchString(m.Workspace) || !token.MatchString(m.Organization) || (!strings.HasPrefix(m.Organization, "org") || len(m.Organization) <= 3) ||
		m.Project != "" && (!token.MatchString(m.Project) || !strings.HasPrefix(m.Project, "proj_") || len(m.Project) <= 5) || m.Resources == nil && len(m.Include) == 0 {
		return nil, errors.New("Set version 1, a workspace, organization and resources or include. Use a literal project ID for project resources.")
	}
	if m.Resources == nil {
		m.Resources = map[string]*resource{}
	}
	for _, pattern := range m.Include {
		matches, err := s.expand(pattern)
		if err != nil {
			return nil, err
		}
		for _, p := range matches {
			if _, ok := m.Resources[p]; ok || p == name {
				return nil, errors.New("Each resource path must occur exactly once.")
			}
			info, err := s.stat(p)
			if err != nil {
				return nil, err
			}
			if info.IsDir() {
				m.Resources[p] = &resource{Kind: "skill", Directory: p, Ownership: "create"}
			} else {
				m.Resources[p] = &resource{Source: p}
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(m.Resources)) {
		r := m.Resources[key]
		if r == nil || !localPath(key) || secret([]byte(key), secrets) {
			return nil, errPath
		}
		if r.Source != "" {
			if err := s.definition(r); err != nil {
				return nil, fmt.Errorf("Resource %s. %w", key, err)
			}
		}
		if err := r.validate(m.Project); err != nil {
			return nil, fmt.Errorf("Resource %s. %w", key, err)
		}
		if r.Kind == "skill" {
			if err := s.skill(r); err != nil {
				return nil, fmt.Errorf("Resource %s. %w", key, err)
			}
		}
		if r.Kind == "skill" {
			r.digest = digest(r.content)
		} else {
			r.origin = r.Source
			r.digest = digest(r)
		}
	}
	m.order, err = ordered(m.Resources)
	if err != nil {
		return nil, err
	}
	m.fingerprint = digest(s.inputs)
	return m, nil
}

func frontmatter(data []byte) ([]byte, string, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	if !utf8.Valid(data) || !strings.HasPrefix(text, "---\n") {
		return nil, "", badSource
	}
	header, body, ok := strings.Cut(text[4:]+"\n", "\n---\n")
	if !ok {
		return nil, "", badSource
	}
	return []byte(header), strings.TrimSuffix(body, "\n"), nil
}

func (s sources) definition(r *resource) error {
	source, kind := r.Source, r.Kind
	if r.ID != "" || r.Ownership != "" || r.Depends != nil || r.Fields != nil || r.Directory != "" || r.Bundle != "" || r.SHA256 != "" || r.Files != nil || r.UserID != "" || r.ProjectRef != "" {
		return errors.New("Only kind can accompany source.")
	}
	data, err := s.read(source)
	if err != nil {
		return err
	}
	ext := path.Ext(source)
	var prose string
	switch ext {
	case ".md":
		data, prose, err = frontmatter(data)
		if err != nil {
			return err
		}
	case ".yaml", ".yml", ".json":
	default:
		return badSource
	}
	var def resource
	if err := decodeSource(data, ext, &def, s.secrets); err != nil {
		return err
	}
	if def.Source != "" || kind != "" && def.Kind != "" && def.Kind != kind {
		return errors.New("Resource source or kind conflicts with the referring file.")
	}
	if kind != "" {
		def.Kind = kind
	}
	if ext == ".md" {
		if _, ok := def.Fields["instructions"]; ok || def.Kind != "agent" || def.Fields == nil {
			return errors.New("Markdown bodies supply agent instructions. Do not also declare instructions.")
		}
		def.Fields["instructions"] = prose
	}
	def.Source = source
	*r = def
	return nil
}

// Stable traversal also determines which ready operation runs first.
func ordered(resources map[string]*resource) ([]string, error) {
	marks := map[string]byte{}
	var result []string
	var visit func(string) error
	visit = func(k string) error {
		if marks[k] == 2 {
			return nil
		}
		r := resources[k]
		if r == nil || marks[k] == 1 {
			return badReference
		}
		marks[k] = 1
		deps := slices.Clone(r.Depends)
		if r.ProjectRef != "" {
			if p := resources[r.ProjectRef]; p == nil || p.Kind != "project" {
				return badReference
			}
			deps = append(deps, r.ProjectRef)
		}
		if skills, ok := r.Fields["skills"].([]any); ok {
			for _, ref := range skills {
				k, ok := ref.(string)
				if !ok || resources[k] == nil || resources[k].Kind != "skill" {
					return badReference
				}
				deps = append(deps, k)
			}
		}
		slices.Sort(deps)
		r.Depends = slices.Compact(deps)
		for _, dep := range r.Depends {
			if err := visit(dep); err != nil {
				return err
			}
		}
		marks[k] = 2
		result = append(result, k)
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(resources)) {
		if err := visit(key); err != nil {
			return nil, err
		}
	}
	return result, nil
}
