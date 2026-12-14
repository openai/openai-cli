package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestProjectConfigAmbiguousSkillUpload(t *testing.T) {
	for _, update := range []bool{false, true} {
		t.Run(fmt.Sprintf("update=%t", update), func(t *testing.T) {
			var mu sync.Mutex
			version := 0
			var upload []byte
			badContent := true
			cli := newConfigCLI(t, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /skills", "POST /skills/skill_demo/versions":
					version++
					reader, _, err := r.FormFile("files")
					if err != nil {
						t.Error(err)
						return
					}
					defer reader.Close()
					upload, err = io.ReadAll(reader)
					if err != nil {
						t.Error(err)
						return
					}
					archive, err := zip.NewReader(bytes.NewReader(upload), int64(len(upload)))
					if err != nil || len(archive.File) != 1 || archive.File[0].Name != "SKILL.md" {
						t.Error("wrong skill files")
						return
					}
					if version > 1 && r.FormValue("default") != "true" {
						t.Error("missing default version")
					}
					if !update || version > 1 {
						http.Error(w, "private-body", 500)
						return
					}
					fallthrough
				case "GET /skills/skill_demo":
					_, _ = fmt.Fprintf(w, `{"object":"skill","id":"skill_demo","latest_version":"%d","default_version":"%d"}`, version, version)
				case fmt.Sprintf("GET /skills/skill_demo/versions/%d/content", version):
					w.Header().Set("Content-Type", "application/zip")
					if badContent {
						_, _ = io.WriteString(w, "private-body")
						return
					}
					_, _ = w.Write(upload)
				default:
					t.Errorf("unexpected route %s", r.URL.Path)
				}
			})
			dir := filepath.Join(filepath.Dir(cli.file), "skill")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			write := func(text string) {
				if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: example\ndescription: demo\n---\n"+text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			cli.source("resources: {skill: {kind: skill, ownership: create, directory: skill}}\n")
			write("private-prose")
			expected := 1
			if update {
				cli.apply(0, cli.plan(0), false)
				write("private-prose version two")
				expected++
			}
			p := cli.plan(0)
			if got := cli.apply(1, p, false); !strings.Contains(got.stderr, "unknown") {
				t.Fatal("ambiguous write reported as safe")
			}
			cli.apply(1, p, true)
			cli.apply(1, p, true, "--resolve", "skill_demo")
			cli.apply(1, p, true, "--resolve", "skill_demo@latest")
			id := fmt.Sprintf("skill_demo@%d", expected)
			cli.apply(1, p, true, "--resolve", id)
			mu.Lock()
			badContent = false
			mu.Unlock()
			cli.apply(0, p, true, "--resolve", id)
			if cli.plan(0).Operations[0].Action != "unchanged" {
				t.Error("resolved skill should be stable")
			}
			if !update {
				cli.source("resources: {}\n")
				if cli.plan(1, "--prune").Operations[0].Reason != "unowned_resource" {
					t.Error("uncertain ownership allowed prune")
				}
			}
			mu.Lock()
			defer mu.Unlock()
			if version != expected {
				t.Error("automatically repeated an ambiguous upload")
			}
		})
	}
}

func TestProjectConfigNeverUsesLatestAsPinnedVersion(t *testing.T) {
	var writes atomic.Int32
	cli := newConfigCLI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			writes.Add(1)
		}
		if r.URL.Path != "/skills" {
			t.Error("unresolved version reached another route")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"skill","id":"skill_demo","latest_version":"latest","default_version":"latest"}`)
	})
	dir := filepath.Join(filepath.Dir(cli.file), "skill")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: example\ndescription: demo\n---\nTest.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cli.source("resources:\n  skill: {kind: skill, ownership: create, directory: skill}\n  env: {kind: environment-template, ownership: create, fields: {skills: [skill]}}\n")
	p := cli.plan(0)
	cli.apply(1, p, false)
	cli.apply(1, p, true, "--resolve", "skill_demo@latest")
	if writes.Load() != 1 || cli.plan(1).Operations[0].Reason != "resume_previous_plan" {
		t.Fatal("unverified skill accepted or retried")
	}
}
