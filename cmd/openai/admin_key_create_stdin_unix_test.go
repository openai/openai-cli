//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestMainAdminKeyCreateCancelsStalledStdin(t *testing.T) {
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(signal.String(), func(t *testing.T) {
			server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
			destination := filepath.Join(t.TempDir(), "key.json")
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
