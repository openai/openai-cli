//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestInventoryBlockedOutputInterrupt(t *testing.T) {
	var body strings.Builder
	body.WriteString(`{"object":"list","data":[`)
	for i := 0; i < 35000; i++ {
		if i > 0 {
			body.WriteByte(',')
		}
		fmt.Fprintf(&body, `{"id":"file_%05d","object":"file"}`, i)
	}
	body.WriteString(`],"has_more":false}`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body.String())
	}))
	defer server.Close()

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	child := exec.CommandContext(ctx, binary, "-test.run=^TestMainDispatchProcess$", "--", "openai", "--format", "json", "inventory", "export", "--project-id", "proj_synthetic", "--family", "files")
	child.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-api-key", "OPENAI_PROJECT_ID=proj_synthetic", "OPENAI_CLI_NO_UPDATE_CHECK=1", "NO_COLOR=1"}
	var stderr bytes.Buffer
	child.Stderr = &stderr
	stdout, err := child.StdoutPipe()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	waited := false
	defer func() {
		cancel()
		_ = stdout.Close()
		if !waited {
			<-done
		}
	}()

	ready := make(chan error, 1)
	go func() {
		var b [1]byte
		_, err := io.ReadFull(stdout, b[:])
		ready <- err
	}()
	select {
	case err := <-ready:
		if err != nil {
			t.Fatalf("output did not start: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("output did not start before timeout")
	}
	select {
	case err := <-done:
		waited = true
		t.Fatalf("command exited before blocking: %v, stderr=%q", err, stderr.String())
	case <-time.After(250 * time.Millisecond):
	}
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		waited = true
		if err == nil {
			t.Fatal("interrupt returned success")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked output did not exit after interrupt")
	}
}
func TestInventoryCollectionInterrupt(t *testing.T) {
	started := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=TestMainDispatchProcess$", "--", "openai", "--format", "json", "inventory", "export", "--project-id", "proj_synthetic", "--family", "files")
	child.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-api-key", "OPENAI_PROJECT_ID=proj_synthetic", "OPENAI_CLI_NO_UPDATE_CHECK=1", "NO_COLOR=1"}
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("command exited before request: %v, stderr=%q", err, stderr.String())
	case <-ctx.Done():
		t.Fatal("request did not start before timeout")
	}
	if err := child.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("interrupt returned success")
		}
	case <-time.After(3 * time.Second):
		cancel()
		<-done
		t.Fatal("collection did not exit after interrupt")
	}
	var report struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name     string `json:"name"`
			Selected bool   `json:"selected"`
			Status   string `json:"status"`
		} `json:"families"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("invalid report: %v, stdout=%q", err, stdout.String())
	}
	selected := 0
	for _, family := range report.Families {
		if family.Selected {
			selected++
			if family.Name != "files" || family.Status != "cancelled" {
				t.Fatalf("unexpected selected family: %+v", family)
			}
		}
	}
	if report.Complete || selected != 1 {
		t.Fatalf("unexpected report: %s", stdout.String())
	}
}
