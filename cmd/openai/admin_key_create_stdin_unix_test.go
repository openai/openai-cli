//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"golang.org/x/sys/unix"
)

func TestMainAdminKeyCreateCancelsStalledStdin(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
			destination := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
			result := runBatchesPipeInput(t, server, `{"name":"synthetic-admin-key"`, false, signal,
				"--format-error", "json", "--admin-api-key", "synthetic-admin",
				"admin", "admin-api-keys", "create", "--secret-output", destination)
			assertAdminKeyCreateFailure(t, result, 128+int(signal), "operation_canceled", "not_sent", 0)
			if len(requests) != 0 {
				t.Fatal("canceled Admin key creation dispatched a request")
			}
			if _, err := os.Lstat(destination); !os.IsNotExist(err) {
				t.Fatalf("canceled Admin key creation reserved a destination: %v", err)
			}
		})
	}
}

func TestMainAdminKeyCreateCancelsTerminalStdin(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix terminal stdin test")
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
			destination := filepath.Join(fileperms.PrivateTempDir(t), "key.json")
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, python, "-I", "-B", "-c", adminKeyTerminalStdinPTY,
				strconv.Itoa(int(signal)), binary, "-test.run=^TestMainDispatchProcess$", "--",
				"openai", "--format-error", "json", "admin", "admin-api-keys", "create",
				"--name", "@-", "--secret-output", destination)
			child.Env = append(keyInventoryEnv(server), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
			diagnostic, err := child.Output()
			if err != nil {
				if status, ok := err.(*exec.ExitError); ok {
					t.Fatalf("terminal stdin fixture failed: %v: %s", err, status.Stderr)
				}
				t.Fatal(err)
			}
			result := mainDispatchResult{128 + int(signal), "", string(diagnostic)}
			assertAdminKeyCreateFailure(t, result, result.code, "operation_canceled", "not_sent", 0)
			if len(requests) != 0 {
				t.Fatal("canceled terminal input dispatched an Admin key request")
			}
			if _, err := os.Lstat(destination); !os.IsNotExist(err) {
				t.Fatalf("canceled terminal input reserved a destination: %v", err)
			}
		})
	}
}

// Fill past the PTY's input queue to prove the CLI is reading before signaling.
// Keep the master open until the process exits, so EOF cannot release the read.
const adminKeyTerminalStdinPTY = `
import os, pty, select, subprocess, sys, time, tty

master, terminal = pty.openpty()
try:
    tty.setraw(terminal)
    os.set_blocking(master, False)
    child = subprocess.Popen(sys.argv[2:], stdin=terminal,
                             stdout=subprocess.PIPE, stderr=subprocess.PIPE)
    try:
        remaining = 1 << 20
        data = b"x" * 4096
        deadline = time.monotonic() + 5
        while remaining:
            assert child.poll() is None and time.monotonic() < deadline, "terminal input was not consumed"
            if select.select([], [master], [], 0.02)[1]:
                try:
                    remaining -= os.write(master, data[:remaining])
                except BlockingIOError:
                    pass
        signum = int(sys.argv[1])
        child.send_signal(signum)
        stdout, stderr = child.communicate(timeout=4)
        assert child.returncode == 128 + signum, child.returncode
        assert not stdout, "cancellation unexpectedly wrote stdout"
        sys.stdout.buffer.write(stderr)
    finally:
        if child.poll() is None:
            child.kill()
            child.wait()
finally:
    os.close(terminal)
    os.close(master)
`

func TestMainAdminKeyCreateCancelsNamedFIFO(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	directory := fileperms.PrivateTempDir(t)
	source := filepath.Join(directory, "name.fifo")
	destination := filepath.Join(directory, "key.json")
	if err := unix.Mkfifo(source, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	child := batchesWorkflowProcess(t, ctx, server, "--format-error", "json",
		"--admin-api-key", "synthetic-admin", "admin", "admin-api-keys", "create",
		"--name", "@"+source, "--secret-output", destination)
	// The complete pipe request must release signal ownership before the
	// subsequent text operand opens and reads its separate named FIFO.
	pipe, producer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	defer producer.Close()
	if _, err := io.WriteString(producer, `{"expires_in_seconds":null}`); err != nil {
		t.Fatal(err)
	}
	if err := producer.Close(); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	child.Stdin, child.Stdout, child.Stderr = pipe, &stdout, &stderr
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	waited := false
	defer func() {
		if !waited {
			cancel()
			<-finished
		}
	}()
	for {
		fd, err := unix.Open(source, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err == nil {
			defer unix.Close(fd)
			if _, err := unix.Write(fd, []byte("synthetic")); err != nil {
				t.Fatal(err)
			}
			break
		}
		if err != unix.ENXIO {
			t.Fatal(err)
		}
		select {
		case err := <-finished:
			waited = true
			t.Fatalf("CLI exited before reading the FIFO: %v: %s", err, stderr.String())
		case <-ctx.Done():
			t.Fatal("CLI did not open the test FIFO")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitErr := <-finished
	waited = true
	var exit *exec.ExitError
	if !errors.As(waitErr, &exit) {
		t.Fatalf("FIFO cancellation did not terminate the process: %v", waitErr)
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok || status.Signal() != syscall.SIGTERM {
		t.Fatalf("FIFO cancellation did not preserve default SIGTERM: %v: %s", waitErr, stderr.String())
	}
	if stdout.Len() != 0 || stderr.Len() != 0 || len(requests) != 0 {
		t.Fatal("FIFO cancellation wrote output or dispatched a request")
	}
	if _, err := os.Lstat(destination); !os.IsNotExist(err) {
		t.Fatalf("canceled FIFO input reserved a destination: %v", err)
	}
}
