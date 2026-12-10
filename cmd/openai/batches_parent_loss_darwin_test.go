//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// This observes one non-TTY macOS case, not all parent or terminal lifecycles.
func TestMainBatchesLauncherDeathNonTTY(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var requests atomic.Int32
	var unexpected atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/batches/batch_synthetic" {
			unexpected.Store(true)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, batchesWorkflowResponse("completed", batchesWorkflowCounts))
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "child.pid")
	outfile := filepath.Join(dir, "out.json")
	errfile := filepath.Join(dir, "err.txt")
	delegate := batchesWorkflowProcess(t, ctx, server, "batches", "retrieve", "batch_synthetic", "--wait", "--poll-interval", "60s", "--format", "json")
	script := `"$@" >"$OUTFILE" 2>"$ERRFILE" & echo $! >"$PIDFILE"; wait`
	launcher := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c", script, "launcher"}, delegate.Args...)...)
	launcher.Env = append(delegate.Env, "HOME="+dir, "TMPDIR="+dir, "PIDFILE="+pidfile, "OUTFILE="+outfile, "ERRFILE="+errfile)
	launcher.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := launcher.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := launcher.Process.Pid
	pid := 0
	released := false
	defer func() {
		if !released {
			close(release)
		}
		if launcher.ProcessState == nil {
			_ = syscall.Kill(-pgid, syscall.SIGKILL)
			_ = launcher.Wait()
		}
		if pid > 0 {
			if group, err := syscall.Getpgid(pid); err == nil && group == pgid {
				_ = syscall.Kill(-pgid, syscall.SIGKILL)
			}
		}
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("synthetic request never started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(pidfile)
		if err == nil {
			pid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			if pid > 0 {
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("launcher did not publish its child PID")
	}
	if group, err := syscall.Getpgid(pid); err != nil || group != pgid {
		t.Fatalf("child not in owned process group: group=%d err=%v", group, err)
	}
	if err := launcher.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := launcher.Wait(); err == nil {
		t.Fatal("launcher unexpectedly exited successfully")
	}
	if status, ok := launcher.ProcessState.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("launcher was not terminated by SIGKILL")
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("child did not survive launcher loss: %v", err)
	}
	close(release)
	released = true
	completed := false
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(outfile)
		if err == nil {
			var v struct {
				Status string `json:"status"`
			}
			if json.Unmarshal(b, &v) == nil && v.Status == "completed" {
				completed = true
				break
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !completed {
		t.Fatal("orphaned child did not write the synthetic completed result")
	}
	gone := false
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := syscall.Getpgid(pid); err != nil {
			gone = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !gone {
		t.Fatal("child did not exit after receiving the result")
	}
	stderr, _ := os.ReadFile(errfile)
	if requests.Load() != 1 || unexpected.Load() || strings.Contains(string(stderr), "sk-fake-batches-test") {
		t.Fatalf("requests=%d unexpected=%v stderr=%q", requests.Load(), unexpected.Load(), stderr)
	}
}
