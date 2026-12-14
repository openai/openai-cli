//go:build ignore

// Run the installed release against a loopback API in the disposable installer job.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const key = "fake-first-use-fixture"
const model = "gpt-6.2-astra"

func require(ok bool, message string) {
	if !ok {
		log.Fatal(message)
	}
}

func main() {
	// These executable hashes belong to the attested v1.63.1 ZIPs.
	want := map[string]string{
		"darwin/amd64":  "3d7a63619599b9f29cdbe4d213d8c3e248cd31e305dfa6514134e19ca52b6eb4",
		"darwin/arm64":  "62be3ef949e5f7d6c8728163d7f4b2982061f0a2609df5af719aa9d22900d99a",
		"windows/amd64": "b601941b6f68f25f8e46052b85ad467166ab2c7026ef82fc01beec454aa92f0a",
		"windows/arm64": "0b0eacf02d8a474dae71bf14f66156c33bd9fc205b9f5649e26110ccb5423755",
	}[runtime.GOOS+"/"+runtime.GOARCH]
	require(want != "" && len(os.Args) == 2 && filepath.IsAbs(os.Args[1]), "expected a native platform and an absolute installation path")
	exe, err := exec.LookPath("openai")
	require(err == nil && filepath.IsAbs(exe), "openai is missing from PATH")
	info, err := os.Lstat(os.Args[1])
	require(err == nil && info.Mode().IsRegular(), "expected a regular installed executable")
	selected, err := os.Stat(exe)
	require(err == nil && os.SameFile(info, selected), "PATH selected a different executable")
	verify := func() {
		f, err := os.Open(exe)
		require(err == nil, "cannot open installed executable")
		h := sha256.New()
		_, err = io.Copy(h, f)
		require(f.Close() == nil && err == nil && fmt.Sprintf("%x", h.Sum(nil)) == want, "installed executable digest mismatch")
	}
	verify()

	var mu sync.Mutex
	var events []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer "+key {
			switch events[len(events)-1] {
			case "GET /v1/models":
				fmt.Fprintf(w, `{"object":"list","data":[{"id":%q,"object":"model","owned_by":"fixture"}]}`, model)
				return
			case "POST /v1/responses":
				var request struct{ Model, Input string }
				if json.NewDecoder(r.Body).Decode(&request) == nil && request.Model == model && request.Input == "Return the number seven." {
					fmt.Fprint(w, `{"id":"resp_fixture","object":"response","status":"completed","output":[{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"7","annotations":[]}]}]}`)
					return
				}
			}
		}
		http.Error(w, "unexpected fixture request", http.StatusBadRequest)
	}))
	defer server.Close()
	env := []string{"OPENAI_CLI_NO_UPDATE_CHECK=1", "OPENAI_BASE_URL=" + server.URL + "/v1", "NO_COLOR=1"}
	for _, name := range []string{"HOME", "PATH", "SHELL", "TMPDIR", "SystemRoot", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "TEMP", "TMP"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	run := func(auth bool, args ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Env = env
		if auth {
			cmd.Env = append(cmd.Env, "OPENAI_API_KEY="+key)
		}
		var out, diagnostics bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &diagnostics
		err := cmd.Run()
		require(!strings.Contains(out.String()+diagnostics.String(), key), "fixture credential appeared in output")
		require(err == nil, "first use failed at "+args[0])
		return strings.TrimSpace(out.String())
	}
	status := func(configured bool) {
		var s struct {
			Offline, Verified *bool
			API               struct{ Configured *bool } `json:"api_credential"`
			Admin             struct{ Configured *bool } `json:"admin_credential"`
		}
		require(json.Unmarshal([]byte(run(configured, "auth", "status", "--format", "json")), &s) == nil &&
			s.Offline != nil && *s.Offline && s.Verified != nil && !*s.Verified && s.API.Configured != nil && *s.API.Configured == configured &&
			s.Admin.Configured != nil && !*s.Admin.Configured, "unexpected offline credential state")
	}
	require(run(false, "--version") == "openai version 1.63.1", "wrong installed version")
	require(run(false, "tokenizer", "count", "--text", "Hello", "--number") == "1", "wrong offline token count")
	status(false)
	status(true)
	help := run(false, "help", "setup")
	require(strings.Contains(help, "OPENAI_API_KEY") && strings.Contains(help, "openai models list"), "missing shell setup guidance")
	var models []struct{ ID string }
	require(json.Unmarshal([]byte(run(true, "models", "list", "--format", "json")), &models) == nil &&
		len(models) == 1 && models[0].ID == model, "wrong model list")
	var reply struct {
		ID, Object, Status string
		Output             []struct {
			ID, Type, Role, Status string
			Content                []struct{ Type, Text string }
		}
	}
	require(json.Unmarshal([]byte(run(true, "responses", "create", "--model", model, "--input", "Return the number seven.", "--format", "json")), &reply) == nil &&
		reply.ID == "resp_fixture" && reply.Object == "response" && reply.Status == "completed" &&
		len(reply.Output) == 1, "wrong Responses output")
	message := reply.Output[0]
	require(message.ID == "msg_fixture" && message.Type == "message" && message.Role == "assistant" &&
		message.Status == "completed" && len(message.Content) == 1 &&
		message.Content[0].Type == "output_text" && message.Content[0].Text == "7", "wrong Responses output")
	status(false)
	mu.Lock()
	require(strings.Join(events, ",") == "GET /v1/models,POST /v1/responses", "unexpected API requests")
	mu.Unlock()
	verify()
	fmt.Printf("Verified first use on %s/%s: v1.63.1 SHA256=%s, offline setup, one model list, one response, no retained key.\n", runtime.GOOS, runtime.GOARCH, want)
}
