package projectconfig

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func fixture(t *testing.T, dir, name, body string) string {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return full
}

const targetYAML = "version: 1\nworkspace: test\norganization: org_test\nproject: proj_test\n"
const skillDoc = "---\nname: test\ndescription: Test the example\n---\nHelp.\n"

func TestManifestDiscoveryAndVersions(t *testing.T) {
	dir := t.TempDir()
	fixture(t, dir, "agents/a.md", "---\nownership: create\nfields:\n  model: synthetic\n  metadata: {team: test}\n---\nUse the test skill.\n")
	fixture(t, dir, "skills/one/SKILL.md", skillDoc)
	fixture(t, dir, "templates/test.json", `{"kind":"environment-template","ownership":"create","fields":{"skills":["skills/one"]}}`)
	filename := fixture(t, dir, "config.yaml", targetYAML+`include: ["templates/*.json", "skills/*"]
resources:
  writer: {source: agents/a.md, kind: agent}
`)
	m, err := loadManifest(filename, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.order, []string{"skills/one", "templates/test.json", "writer"}) || m.Resources["writer"].Fields["instructions"] != "Use the test skill.\n" {
		t.Fatalf("unexpected order or prose: %v", m.order)
	}
	tmpl := m.Resources["templates/test.json"]
	st := state{Resources: map[string]record{"skills/one": {Kind: "skill", ID: "skill_123"}}}
	if _, err := resolve(tmpl, st, nil); err == nil {
		t.Fatal("unresolved version accepted")
	}
	for _, version := range []string{"latest", "default", "0", "-1", "+2", "1.1", "v7", "01"} {
		st.Resources["skills/one"] = record{Kind: "skill", ID: "skill_123", Version: version}
		if _, err := resolve(tmpl, st, nil); err == nil {
			t.Errorf("unresolved skill version %q accepted", version)
		}
	}
	st.Resources["skills/one"] = record{Kind: "skill", ID: "skill_123", Version: "7"}
	got, err := resolve(tmpl, st, nil)
	if err != nil || digest(got) != digest(object{"skills": []any{object{"type": "skill_reference", "skill_id": "skill_123", "version": "7"}}}) {
		t.Fatalf("wrong reference: %v %v", got, err)
	}
	if diff(operation{Action: "unchanged", Kind: "environment-template"}, record{}, got, got).Action != "unchanged" {
		t.Error("stable reference changed")
	}
	fixture(t, dir, "skills/one/SKILL.md", skillDoc+"new\n")
	next, err := loadManifest(filename, nil)
	if err != nil || next.fingerprint == m.fingerprint || next.Resources["skills/one"].digest == m.Resources["skills/one"].digest {
		t.Fatal("skill bytes not bound to preview")
	}
}

func TestManifestRejectsInvalidInput(t *testing.T) {
	dir := t.TempDir()
	for _, body := range []string{
		"resources: {}\n---\nresources: {}",
		"resources: &x {}", "resources: {}\nresources: {}",
		"resources: {a: null}", "resources: {a: {kind: agent, id: sessions, ownership: adopt, fields: {model: test}}}", "resources: {a: {kind: vault, ownership: create, fields: {}, depends_on: [null]}}", "resources: {a: {kind: deployment, ownership: create, fields: {}}}",
		"resources: {a: {kind: vault, ownership: create, fields: {password: no}}}",
		"resources: {a: {kind: vault, ownership: create, fields: {metadata: {api_key: value}}}}",
		"resources: {a: {kind: agent, ownership: create, fields: {model: synthetic, instructions: synthetic-private}}}",
		"resources: {a: {kind: agent, ownership: create, fields: {model: synthetic, instructions: \"synthetic-\\u0070rivate\"}}}",
		"resources: {a: {kind: agent, ownership: create, fields: {model: null}}}",
		"resources: {a: {kind: vault, ownership: create, fields: {}, depends_on: [missing]}}",
		"resources: {a: {kind: vault, ownership: create, fields: {}, depends_on: [b]}, b: {kind: vault, ownership: create, fields: {}, depends_on: [a]}}",
		"resources: {a: {kind: skill, ownership: create, directory: ../bad}}",
		"resources: {a: {kind: skill, ownership: create, directory: one, files: ['../a']}}",
		"resources: {a: {kind: vault, id: vault_1, ownership: create, fields: {}}}",
		"resources: {a: {kind: vault, ownership: adopt, fields: {}}}",
		"include: ['../*.json']", "include: ['unknown/*']", "include: ['/tmp/*.yaml']",
	} {
		source := fixture(t, dir, "config.yaml", targetYAML+body+"\n")
		_, err := loadManifest(source, []string{"synthetic-private"})
		if err == nil || strings.Contains(err.Error(), "synthetic-private") {
			t.Errorf("unsafe input: %s", body)
		}
	}
	fixture(t, dir, "bad.json", "kind: vault\nownership: create\nfields: {}")
	if _, err := loadManifest(fixture(t, dir, "config.yaml", targetYAML+"include: [bad.json]"), nil); err == nil {
		t.Fatal("YAML accepted as JSON")
	}
}

func TestManifestRejectsLinks(t *testing.T) {
	dir := t.TempDir()
	ext := fixture(t, t.TempDir(), "sample.json", `{"kind":"vault","ownership":"create","fields":{}}`)
	if err := os.Symlink(ext, filepath.Join(dir, "link.json")); err != nil {
		t.Skip("links unavailable")
	}
	if _, err := loadManifest(fixture(t, dir, "config.yaml", targetYAML+"include: ['*.json']"), nil); err == nil {
		t.Fatal("symlink followed")
	}
	if err := os.Symlink(filepath.Dir(ext), filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	if _, err := loadManifest(fixture(t, dir, "config.yaml", targetYAML+"include: ['outside/*.json']"), nil); err == nil {
		t.Fatal("directory link followed")
	}
}

func TestPinnedSkillBundle(t *testing.T) {
	rev := strings.Repeat("a", 40)
	b := bundle{Repository: "example/repo", Revision: rev, Directory: "skills/test"}
	mode := "100644"
	read := func(route string, out any) error {
		var data object
		switch route {
		case "commits/" + rev:
			data = object{"sha": rev, "tree": object{"sha": rev}}
		case "trees/" + rev + "?recursive=1":
			data = object{"sha": rev, "truncated": false, "tree": []any{object{"path": "skills/test/SKILL.md", "type": "blob", "mode": mode, "sha": rev}}}
		case "blobs/" + rev:
			data = object{"sha": rev, "encoding": "base64", "content": []byte(skillDoc)}
		default:
			t.Fatal("unapproved route")
		}
		return json.Unmarshal(encoded(data), out)
	}
	if b.fetch(func(string, any) error { return errors.New("private response") }, nil) != errBundle {
		t.Fatal("leaked offline failure")
	}
	if err := b.fetch(read, nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	data := encoded(b)
	file := fixture(t, dir, "bundle.json", string(data))
	source := fixture(t, dir, "config.yaml", targetYAML+"resources:\n  skill: {kind: skill, ownership: create, bundle: bundle.json, sha256: "+hash(data)+"}\n")
	m, err := loadManifest(source, nil)
	if err != nil || !strings.Contains(m.Resources["skill"].origin, rev) {
		t.Fatal("pinned bundle unavailable", err)
	}
	if err := os.WriteFile(file, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadManifest(source, nil); err == nil {
		t.Error("modified bundle accepted")
	}
	mode = "120000"
	if b.fetch(read, nil) == nil {
		t.Error("symlink accepted")
	}
	b.Revision = "main"
	if b.fetch(read, nil) == nil {
		t.Error("mutable ref accepted")
	}
}

func TestFieldOwnership(t *testing.T) {
	current := object{"model": "demo", "name": "managed", "instructions": "old", "metadata": object{"unmanaged": "keep"}}
	op := diff(operation{Kind: "agent", Action: "unchanged"}, record{Fields: []string{"model", "name", "instructions"}}, current, object{"model": "demo", "instructions": ""})
	if !slices.Equal(op.Set, []string{"instructions"}) || !slices.Equal(op.Clear, []string{"name"}) {
		t.Fatalf("incorrect empty and missing fields: %+v", op)
	}
	op = diff(operation{Kind: "agent", Action: "unchanged"}, record{}, current, object{"name": nil})
	if op.Action != "clear" || !slices.Equal(op.Clear, []string{"name"}) {
		t.Fatal("explicit null lost")
	}
	if op = diff(operation{Kind: "project"}, record{Fields: []string{"name"}}, current, object{}); op.Action != "blocked" {
		t.Fatal("unsupported clear accepted")
	}
	if op = diff(operation{Kind: "agent"}, record{}, object{}, object{"model": "demo"}); op.Action != "blocked" {
		t.Fatal("missing retrieval accepted")
	}
}

func TestSharedSkillInputsMustAgree(t *testing.T) {
	dir := t.TempDir()
	const name = "shared/SKILL.md"
	fixture(t, dir, name, skillDoc)
	file := fixture(t, dir, "config.yaml", targetYAML+`resources:
  first: {kind: skill, directory: shared, ownership: create}
  second: {kind: skill, directory: shared, ownership: create}
`)
	approved, err := loadManifest(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Resources["first"].digest != approved.Resources["second"].digest {
		t.Fatal("identical shared skill inputs produced different content")
	}

	// Change the file between the two resources' reads, restoring the approved
	// version for the second read. Neither individual read sees a concurrent write.
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := sources{root: root, inputs: map[string]string{}}
	fixture(t, dir, name, skillDoc+"Changed.\n")
	if err := s.skill(&resource{Directory: "shared"}); err != nil {
		t.Fatal(err)
	}
	fixture(t, dir, name, skillDoc)
	if err := s.skill(&resource{Directory: "shared"}); err == nil || !strings.Contains(err.Error(), "shared source file changed") {
		t.Fatalf("expected a changed source error, got %v", err)
	}
	if s.inputs[name] != hash([]byte(skillDoc+"Changed.\n")) {
		t.Fatal("replaced the fingerprint of the first read")
	}
}
