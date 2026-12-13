//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/requestflag"
)

const batchesLauncherResponse = `{
	"id": "batch_synthetic",
	"object": "batch",
	"endpoint": "/v1/responses",
	"input_file_id": "file_input",
	"completion_window": "24h",
	"status": "completed",
	"created_at": 1711471533,
	"output_file_id": "file_output",
	"error_file_id": "file_error",
	"request_counts": ` + batchesWorkflowCounts + `,
	"future_field": {"exact_integer": 9007199254740993}
}`

// This observes one non-TTY macOS case. The CLI is the launcher's child,
// so the test can check the launcher's wait status but not the CLI's exit code.
func TestMainBatchesLauncherDeathNonTTY(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	want := batchesLauncherResponse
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
			fmt.Fprint(w, want)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	dir := t.TempDir()
	pidfile := filepath.Join(dir, "child.pid")
	outfile := filepath.Join(dir, "out.json")
	errfile := filepath.Join(dir, "err.txt")
	// Give the CLI its own deadline beyond the observation window in case cleanup must stay passive.
	delegate := batchesWorkflowProcess(t, ctx, server, "batches", "retrieve", "batch_synthetic",
		"--wait", "--poll-interval", "60s", "--wait-timeout", "20s", "--format", "json")
	script := `
"$@" >"$OUTFILE" 2>"$ERRFILE" &
echo "$!" >"$PIDFILE"
wait`
	launcher := exec.Command("/bin/sh", append([]string{"-c", script, "launcher"}, delegate.Args...)...)
	launcher.Env = append(delegate.Env, "HOME="+dir, "TMPDIR="+dir, "PIDFILE="+pidfile, "OUTFILE="+outfile, "ERRFILE="+errfile)
	launcher.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	runBatchesLauncherLoss(t, ctx, launcher, pidfile, entered, release)
	if t.Failed() {
		return
	}

	// Read the complete files only after the CLI and its group have disappeared.
	stdout, err := os.ReadFile(outfile)
	if err != nil {
		t.Fatal(err)
	}
	if !matchesBatchesLauncherJSON(stdout, finiteJSONValue(t, want)) {
		t.Fatal("expected one complete copy of the synthetic batch JSON with unique keys")
	}
	stderr, err := os.ReadFile(errfile)
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 || unexpected.Load() {
		t.Fatalf("requests=%d unexpected=%v", requests.Load(), unexpected.Load())
	}
	if len(stderr) != 0 {
		t.Fatalf("expected empty stderr after launcher loss, got %d bytes", len(stderr))
	}
}

func matchesBatchesLauncherJSON(stdout []byte, want any) bool {
	// Require JSON before using the decoder's duplicate-key and exact-number
	// checks. Decoding straight into a map can hide an earlier conflicting status.
	if !json.Valid(stdout) {
		return false
	}
	var got any
	return requestflag.UnmarshalYAMLOrJSON(stdout, &got) == nil && reflect.DeepEqual(got, want)
}

func TestBatchesLauncherFinalJSON(t *testing.T) {
	t.Run("required_fields", func(t *testing.T) {
		// Check the actual fixture against the original response plus the required Batch fields.
		want := finiteJSONValue(t, batchesWorkflowResponse("completed", batchesWorkflowCounts)).(map[string]any)
		want["endpoint"] = "/v1/responses"
		want["completion_window"] = "24h"
		want["created_at"] = json.Number("1711471533")
		if !matchesBatchesLauncherJSON([]byte(batchesLauncherResponse), want) {
			t.Fatal("launcher fixture did not preserve the complete batch response")
		}
		for _, field := range []string{"endpoint", "completion_window", "created_at"} {
			t.Run("missing_"+field, func(t *testing.T) {
				got := finiteJSONValue(t, batchesLauncherResponse).(map[string]any)
				delete(got, field)
				stdout, err := json.Marshal(got)
				if err != nil {
					t.Fatal(err)
				}
				if matchesBatchesLauncherJSON(stdout, want) {
					t.Fatalf("accepted a batch without %s", field)
				}
			})
		}
	})

	const response = `{"status":"completed","future_field":{"exact_integer":9007199254740993}}`
	want := finiteJSONValue(t, response)
	for _, tc := range []struct {
		name, stdout string
		match        bool
	}{
		{"reordered", `{"future_field": {"exact_integer":9007199254740993}, "status":"completed"}`, true},
		{"conflicting_status", `{"status":"failed","status":"completed","future_field":{"exact_integer":9007199254740993}}`, false},
		{"escaped_nested_duplicate", `{"status":"completed","future_field":{"exact_integer":0,"\u0065xact_integer":9007199254740993}}`, false},
		{"rounded_integer", `{"status":"completed","future_field":{"exact_integer":9007199254740992}}`, false},
		{"second_document", response + "\n{}", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := matchesBatchesLauncherJSON([]byte(tc.stdout), want); got != tc.match {
				t.Fatalf("response matched = %t, want %t", got, tc.match)
			}
		})
	}
}

func runBatchesLauncherLoss(t *testing.T, ctx context.Context, launcher *exec.Cmd, pidfile string, entered <-chan struct{}, release chan struct{}) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	if err := launcher.Start(); err != nil {
		writer.Close()
		t.Fatal(err)
	}
	pgid := launcher.Process.Pid
	owner := pgid
	// A direct child holds the group open until the CLI exits. We can reap
	// this reader ourselves before checking that the group is gone.
	holder := exec.Command("/bin/cat")
	holder.Env = []string{}
	holder.Stdin = reader
	holder.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: pgid}
	var pid int
	childGone := false
	// Keep the launcher's PID reserved until we have verified the pipe reader
	// or signaled the group during early cleanup. Both paths share one Wait.
	var waitErr error
	waitStarted := false
	wait := sync.OnceValue(func() <-chan struct{} {
		waitStarted = true
		done := make(chan struct{})
		go func() {
			waitErr = launcher.Wait()
			close(done)
		}()
		return done
	})
	released := false
	// Fatal assertions still run cleanup. Never follow a permission denial
	// with a signal or another process probe.
	denied := false
	defer func() {
		if !released {
			close(release)
		}
		deadline := time.Now().Add(2 * time.Second)
		reap := func() bool {
			select {
			case <-wait():
				if _, ok := waitErr.(*exec.ExitError); waitErr != nil && !ok {
					t.Errorf("reap launcher: %v", waitErr)
					return false
				}
				return true
			case <-time.After(time.Until(deadline)):
				t.Error("timed out reaping launcher")
				return false
			}
		}
		// The context can win the select while Wait reports a permission error.
		// Resolve any started Wait before probing or signaling the group.
		passiveOnly := denied
		if waitStarted && !reap() {
			passiveOnly = true
		}
		if !passiveOnly && !childGone {
			if err := stopBatchesLauncherGroup(pgid, owner); err != nil {
				t.Error(err)
				passiveOnly = true
			}
		}
		if err := writer.Close(); err != nil {
			t.Errorf("release pipe reader: %v", err)
			passiveOnly = passiveOnly || errors.Is(err, os.ErrPermission)
		}
		if !waitStarted && !reap() {
			passiveOnly = true
		}
		if holder.Process != nil {
			done := make(chan error, 1)
			go func() { done <- holder.Wait() }()
			select {
			case err := <-done:
				if _, killed := err.(*exec.ExitError); err != nil && (childGone || !killed) {
					t.Errorf("reap pipe reader: %v", err)
					return
				}
			case <-time.After(time.Until(deadline)):
				t.Error("timed out reaping pipe reader")
				return
			}
		}
		if passiveOnly {
			return
		}
		for time.Now().Before(deadline) {
			if err := syscall.Kill(-pgid, 0); err == syscall.ESRCH {
				return
			} else if err != nil {
				t.Errorf("probe owned group %d: %v", pgid, err)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Errorf("owned group %d remained after cleanup", pgid)
	}()
	if err := holder.Start(); err != nil {
		denied = errors.Is(err, os.ErrPermission)
		t.Fatal(err)
	}
	if group, err := syscall.Getpgid(holder.Process.Pid); err != nil || group != pgid {
		denied = errors.Is(err, os.ErrPermission)
		t.Fatalf("pipe reader not in owned process group: group=%d err=%v", group, err)
	}
	owner = holder.Process.Pid
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("synthetic request never started")
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b, err := os.ReadFile(pidfile)
		if errors.Is(err, os.ErrPermission) {
			denied = true
			t.Fatalf("read launcher PID file: %v", err)
		}
		if err == nil && len(b) > 0 && b[len(b)-1] == '\n' {
			if _, err := fmt.Sscan(string(b), &pid); err != nil {
				t.Fatalf("read child PID: %v", err)
			}
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 1 || pid == owner || pid == pgid {
		t.Fatal("launcher did not publish a distinct child PID")
	}
	if group, err := syscall.Getpgid(pid); err != nil || group != pgid {
		denied = errors.Is(err, os.ErrPermission)
		t.Fatalf("child not in owned process group: group=%d err=%v", group, err)
	}
	if err := launcher.Process.Kill(); err != nil {
		denied = errors.Is(err, os.ErrPermission)
		t.Fatal(err)
	}
	select {
	case <-wait():
	case <-ctx.Done():
		t.Fatal("timed out waiting for launcher death")
	}
	exit, ok := waitErr.(*exec.ExitError)
	if !ok {
		denied = errors.Is(waitErr, os.ErrPermission)
		t.Fatalf("expected launcher signal death, got %v", waitErr)
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("launcher was not terminated by SIGKILL")
	}
	if err := syscall.Kill(pid, 0); err != nil {
		denied = errors.Is(err, os.ErrPermission)
		t.Fatalf("child did not survive launcher loss: %v", err)
	}
	close(release)
	released = true
	deadline = time.Now().Add(4 * time.Second)
	for {
		// On Darwin getpgid can return ESRCH for an unreaped child. A
		// signal-zero check on its PID still sees it until it is reaped.
		// Probing the group while only zombies remain can return EPERM.
		if err := syscall.Kill(pid, 0); err == syscall.ESRCH {
			childGone = true
			return
		} else if err != nil {
			denied = errors.Is(err, os.ErrPermission)
			t.Fatalf("cannot confirm child disappearance: %v", err)
		}
		if !time.Now().Before(deadline) {
			t.Fatal("child did not exit after receiving the result")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func stopBatchesLauncherGroup(pgid, owner int) error {
	if group, err := syscall.Getpgid(owner); err != nil || group != pgid || pgid <= 1 {
		return fmt.Errorf("cannot verify owned group %d for PID %d: group=%d err=%v", pgid, owner, group, err)
	}
	if err := syscall.Kill(-pgid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
		return fmt.Errorf("kill owned group %d: %w", pgid, err)
	}
	return nil
}
