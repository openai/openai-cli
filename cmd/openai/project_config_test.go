package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const configHeader = "version: 1\nworkspace: fixture\norganization: org_test\nproject: proj_test\n"

type configCLI struct {
	t     *testing.T
	file  string
	env   []string
	index int
}

func newConfigCLI(t *testing.T, handler http.HandlerFunc) *configCLI {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	home := t.TempDir()
	return &configCLI{t: t, file: filepath.Join(home, "config.yaml"), env: []string{
		"HOME=" + home, "OPENAI_API_KEY=synthetic-ordinary", "OPENAI_ADMIN_KEY=synthetic-admin", "OPENAI_BASE_URL=" + server.URL,
		"OPENAI_ORG_ID=org_test", "OPENAI_PROJECT_ID=proj_test", "GH_TOKEN=",
	}}
}

func (c *configCLI) source(data string) {
	c.t.Helper()
	if err := os.WriteFile(c.file, []byte(configHeader+data), 0600); err != nil {
		c.t.Fatal(err)
	}
}
func (c *configCLI) run(code int, args ...string) mainDispatchResult {
	c.t.Helper()
	got := runMainDispatchWithEnv(c.t, "bash", c.env, append([]string{"openai", "--format-error", "json", "admin", "config"}, append(args, "--format", "json")...)...)
	if got.code != code || code != 0 && !json.Valid([]byte(got.stderr)) || got.stdout != "" && !json.Valid([]byte(got.stdout)) {
		c.t.Fatalf("%s exit=%d stdout=%s stderr=%s", args[0], got.code, got.stdout, got.stderr)
	}
	for _, word := range []string{"synthetic-ordinary", "synthetic-admin", "private-body", "private-prose", "private-remote"} {
		if strings.Contains(got.stdout+got.stderr, word) {
			c.t.Fatal("config output exposed private data")
		}
	}
	return got
}

type configPreview struct {
	File       string
	Digest     string `json:"approval_sha256"`
	Status     string `json:"status"`
	Operations []struct{ Action, Reason, Kind string }
}

func (c *configCLI) plan(code int, opts ...string) configPreview {
	c.t.Helper()
	c.index++
	p := configPreview{File: filepath.Join(filepath.Dir(c.file), fmt.Sprintf("config %d.plan.json", c.index))}
	result := c.run(code, append([]string{"plan", "--file", c.file, "--out", p.File}, opts...)...)
	saved, err := os.ReadFile(p.File)
	if err != nil || result.stdout != string(saved) || json.Unmarshal(saved, &p) != nil || code == 0 && (p.Status != "ready" || p.Digest == "") || code != 0 && (p.Status != "blocked" || p.Digest != "") {
		c.t.Fatalf("invalid preview: %v %s", err, result.stdout)
	}
	return p
}
func (c *configCLI) apply(code int, p configPreview, resume bool, extra ...string) mainDispatchResult {
	c.t.Helper()
	mode := "--plan"
	if resume {
		mode = "--resume"
	}
	return c.run(code, append([]string{"apply", mode, p.File, "--confirm", p.Digest}, extra...)...)
}

func TestProjectConfigScopeAndApproval(t *testing.T) {
	var calls atomic.Int32
	cli := newConfigCLI(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); http.Error(w, "private-body", 500) })
	const source = "resources:\n  assistant: {kind: agent, ownership: create, fields: {model: fixture, instructions: private-prose}}\n"
	cli.source(source)
	cli.run(0, "validate", "--file", cli.file)
	p := cli.plan(0)
	cli.run(1, "apply", "--plan", p.File, "--confirm", "unreviewed")
	cli.run(1, "plan", "--file", cli.file, "--out", p.File)
	cli.run(1, "plan", "--file", cli.file, "--debug")
	cli.run(1, "plan", "--file", cli.file, "--header", "OpenAI-Project: proj_test")
	cli.run(1, "validate", "--file", "-")
	for _, override := range []string{"OPENAI_PROJECT_ID=proj_other", "OPENAI_ORG_ID=org_other", "OPENAI_BASE_URL=http://127.0.0.1:1", "OPENAI_CUSTOM_HEADERS=X-Test: demo"} {
		original := cli.env
		cli.env = append(cli.env, override)
		cli.apply(1, p, false)
		cli.env = original
	}
	cli.source(source + "# edited\n")
	cli.apply(1, p, false)
	cli.source(source)
	data, err := os.ReadFile(p.File)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.File, []byte(strings.Replace(string(data), `"create"`, `"prune"`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	cli.apply(1, p, false)
	if calls.Load() != 0 {
		t.Fatal("unapproved request")
	}
}

func TestProjectConfigApplyResumeAndPrune(t *testing.T) {
	var mu sync.Mutex
	created := map[string]int{}
	live := map[string]map[string]any{}
	cli := newConfigCLI(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer synthetic-ordinary" || r.Header.Get("OpenAI-Project") != "proj_test" || r.Header.Get("OpenAI-Organization") != "org_test" || r.Header.Get("OpenAI-Beta") != "agents=v1" {
			t.Error("request scope or credentials changed")
		}
		w.Header().Set("Content-Type", "application/json")
		route := r.URL.Path
		if r.Method == "GET" {
			_ = json.NewEncoder(w).Encode(live[route])
			return
		}
		if r.Method == "DELETE" {
			entry := live[route]
			_ = json.NewEncoder(w).Encode(map[string]any{"object": entry["object"].(string) + ".deleted", "id": entry["id"], "deleted": true})
			delete(live, route)
			return
		}
		var body map[string]any
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("unexpected write")
			return
		}
		if route == "/agents" || route == "/vaults" {
			created[route]++
			if route == "/vaults" && created[route] == 1 {
				http.Error(w, "private-body", 429)
				return
			}
			kind := strings.TrimSuffix(route[1:], "s")
			id := kind + "_123"
			route += "/" + id
			live[route] = map[string]any{"object": kind, "id": id, "metadata": map[string]string{"extra": "private-remote"}}
		}
		for k, v := range body {
			live[route][k] = v
		}
		_ = json.NewEncoder(w).Encode(live[route])
	})
	cli.source(`resources:
  keyring: {kind: vault, ownership: create, depends_on: [writer], fields: {name: test}}
  writer: {kind: agent, ownership: create, fields: {name: demo, model: fixture, instructions: private-prose}}
`)
	p := cli.plan(0)
	if p.Operations[0].Kind != "agent" {
		t.Fatal("order ignored")
	}
	got := cli.apply(1, p, false)
	if !strings.Contains(got.stdout, `"completed": 1`) || !strings.Contains(got.stderr, "429") {
		t.Fatal("partial completion lost")
	}
	cli.apply(0, p, true)
	cli.apply(1, p, false)
	p = cli.plan(0)
	if p.Operations[0].Action != "unchanged" {
		t.Fatal("unexpected update")
	}
	mu.Lock()
	if created["/agents"] != 1 || created["/vaults"] != 2 {
		t.Fatal("retried a successful create")
	}
	agent := live["/agents/agent_123"]
	agent["name"] = "changed"
	mu.Unlock()
	if cli.plan(1).Operations[0].Reason != "remote_drift" {
		t.Fatal("drift not blocked")
	}
	forced := cli.plan(0, "--force")
	mu.Lock()
	agent["name"] = "new drift"
	mu.Unlock()
	cli.apply(1, forced, false)
	cli.source("resources:\n  writer: {kind: agent, ownership: create, fields: {model: fixture}}\n")
	p = cli.plan(0, "--force")
	if p.Operations[0].Action != "clear" || p.Operations[1].Action != "retain" {
		t.Fatal("wrong clearing or retention")
	}
	cli.apply(0, p, false)
	mu.Lock()
	if agent["name"] != nil || agent["instructions"] != nil || agent["metadata"] == nil {
		t.Error("unmanaged fields changed or managed fields not cleared")
	}
	mu.Unlock()
	cli.source("resources: {}\n")
	if cli.plan(1, "--prune").Operations[0].Reason != "credential_loss_requires_approval" {
		t.Fatal("credential deletion not gated")
	}
	cli.apply(0, cli.plan(0, "--prune", "--allow-credential-loss"), false)
	mu.Lock()
	defer mu.Unlock()
	if len(live) != 0 {
		t.Fatal("prune incomplete")
	}
}

func TestProjectConfigHTTPFailures(t *testing.T) {
	var code atomic.Int32
	var calls atomic.Int32
	cli := newConfigCLI(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/organization/projects/proj_test/users/user_1" || r.Header.Get("Authorization") != "Bearer synthetic-admin" {
			t.Error("wrong admin request")
		}
		w.Header().Set("Location", "/redirect")
		w.WriteHeader(int(code.Load()))
		_, _ = io.WriteString(w, `{"id":"user_1","id":"user_1","object":"organization.project.user","role":"owner","name":"private-body"}`)
	})
	cli.source("resources:\n  reader: {kind: project-user, ownership: adopt, id: user_1, user_id: user_1, fields: {role: member}}\n")
	for status, reason := range map[int32]string{401: "permission_denied", 403: "permission_denied", 404: "not_found", 405: "unsupported_operation", 409: "conflict", 307: "request_failed", 200: "invalid_response"} {
		calls.Store(0)
		code.Store(status)
		p := cli.plan(1, "--force")
		if !strings.Contains(p.Operations[0].Reason, reason) || calls.Load() != 1 {
			t.Fatalf("unexpected status %d: %+v", status, p)
		}
	}
}
