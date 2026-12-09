//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"golang.org/x/sys/unix"
)

func TestMainAdminKeyCreateRejectsTerminalStdout(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY test")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for the Unix PTY test")
	}
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	args := []string{"openai", "--format", "json", "--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", "stdout"}
	result := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, args, map[string]string{"OPENAI_ADMIN_KEY": "synthetic-admin"})
	assertAdminKeyCreateFailure(t, result, 3, "unsupported_format", "not_sent", 0)
	if len(requests) != 0 {
		t.Fatal("a terminal destination triggered creation")
	}
}

func TestMainAdminKeyCreateReportsReplacedFileAfterDispatch(t *testing.T) {
	path := filepath.Join(fileperms.PrivateTempDir(t), "secret.json")
	moved := path + ".moved"
	const replacement = "unrelated replacement"
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		if err := os.Rename(path, moved); err != nil {
			t.Errorf("move the reserved fixture: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if err := os.WriteFile(path, []byte(replacement), 0o600); err != nil {
			t.Errorf("replace the reserved fixture: %v", err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, fixtureAdminCreateResponse)
	}))
	t.Cleanup(server.Close)
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", path)
	assertAdminKeyCreateFailure(t, result, 1, "secret_delivery_failed", "succeeded", http.StatusOK)
	if !strings.Contains(result.stderr, "key_fixture_created") || requests.Load() != 1 {
		t.Fatal("a delivery failure must identify the created key and make only one request")
	}
	if body, err := os.ReadFile(path); err != nil || string(body) != replacement {
		t.Fatal("the CLI changed a substituted destination")
	}
	if body, err := os.ReadFile(moved); err != nil || len(body) != 0 {
		t.Fatal("the CLI wrote to a moved destination")
	}
}

func TestMainAdminKeyCreateSignalWithFullCombinedOutput(t *testing.T) {
	received := make(chan struct{}, 1)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, fixtureAdminCreateResponse); err != nil {
			t.Errorf("write fixture response: %v", err)
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush fixture response: %v", err)
		}
		select {
		case received <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(server.Close)

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	fillAdminKeyOutputPipe(t, writer)

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestMainDispatchProcess$", "--",
		"openai", "--base-url", server.URL, "--format", "jsonl",
		"admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", "stdout")
	child.Env = []string{"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_ADMIN_KEY=synthetic-admin"}
	child.Stdout, child.Stderr = writer, writer
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer child.Wait()
	select {
	case <-received:
	case <-ctx.Done():
		t.Fatal("CLI did not send its synthetic request")
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := child.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 143 || ctx.Err() != nil {
		t.Fatalf("expected exit 143 with both output streams blocked: %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("Admin key creation sent %d requests", requests.Load())
	}
}

func fillAdminKeyOutputPipe(t *testing.T, writer *os.File) {
	t.Helper()
	fd := int(writer.Fd())
	if err := unix.SetNonblock(fd, true); err != nil {
		t.Fatal(err)
	}
	chunk := bytes.Repeat([]byte{'.'}, 4096)
	for _, payload := range [][]byte{chunk, chunk[:1]} {
		for {
			if _, err := unix.Write(fd, payload); err == nil {
				continue
			} else if errors.Is(err, unix.EAGAIN) {
				break
			} else {
				t.Fatal(err)
			}
		}
	}
	if err := unix.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
}

func TestMainAdminKeyCreateSignalWithBlockedTerminalReceipt(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY test")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	path := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, python, "-c", adminKeyBlockedReceiptPTY, "file", path, binary,
		"-test.run=^TestMainDispatchProcess$", "--", "openai", "--base-url", server.URL,
		"--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", path)
	child.Env = []string{"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_ADMIN_KEY=synthetic-admin"}
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("blocked terminal receipt: %v\n%s", err, out)
	}
	globalFlagsOneRequest(t, requests)
}

const adminKeyBlockedReceiptPTY = `
import json, os, pty, signal, subprocess, sys, termios, time, tty
from pathlib import Path

master, terminal = pty.openpty()
try:
    tty.setraw(terminal)
    os.set_blocking(terminal, False)
    for size in (4096, 1):
        while True:
            try:
                os.write(terminal, b"." * size)
            except BlockingIOError:
                break
    os.set_blocking(terminal, True)
    # Linux can drain a full slave queue into the master before the receipt.
    # Keep output stopped until the child exits, even if space becomes available.
    termios.tcflow(terminal, termios.TCOOFF)
    mode, path = sys.argv[1], Path(sys.argv[2])
    combined = mode == "keyless-combined"
    child = subprocess.Popen(sys.argv[3:], stdin=subprocess.DEVNULL,
                             stdout=terminal, stderr=terminal if combined else subprocess.PIPE)
    try:
        deadline = time.monotonic() + 10
        while not path.exists() or path.stat().st_size == 0:
            assert child.poll() is None and time.monotonic() < deadline
            time.sleep(0.01)
        if mode != "file":
            # The server flushed the keyless response. The receipt must still be
            # blocked, even though there is no secret file to observe.
            try:
                child.wait(timeout=0.25)
                raise AssertionError("receipt did not block")
            except subprocess.TimeoutExpired:
                pass
        child.send_signal(signal.SIGTERM)
        diagnostic = child.communicate(timeout=4)[1]
        assert child.returncode == 143, child.returncode
        if not combined:
            result = json.loads(diagnostic)
            assert result["outcome"] == "succeeded", result
            assert result["code"] == "operation_canceled", result
            assert result["http_status"] == 200, result
            if mode == "file":
                assert result["result"]["delivery_outcome"] == "succeeded"
                assert "value" in json.loads(path.read_bytes())
            else:
                assert result["operation"] == "projects.service-accounts.create", result
                assert result["result"] is None, result
                assert "service-accounts list" in result["next_step"], result
    finally:
        if child.poll() is None:
            child.kill()
            child.wait()
finally:
    try:
        termios.tcflow(terminal, termios.TCOON)
    finally:
        os.close(terminal)
        os.close(master)
`
