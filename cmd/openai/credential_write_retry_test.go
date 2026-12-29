package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/testutil/fileperms"
)

func TestMainCredentialWriteDoesNotRetry(t *testing.T) {
	tests := []struct {
		name, method, path string
		args               []string
		redirect           bool
		adminKeyCreate     bool
	}{
		{
			name:           "admin key",
			method:         http.MethodPost,
			path:           "/v1/organization/admin_api_keys",
			args:           []string{"admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", "stdout", "--format", "json"},
			adminKeyCreate: true,
		},
		{
			name:   "service account with initial key",
			method: http.MethodPost,
			path:   "/v1/organization/projects/proj_fixture/service_accounts",
			args:   []string{"admin", "projects", "service-accounts", "create", "proj_fixture", "--name", "Synthetic"},
		},
		{
			name:     "service account key compatibility alias with redirect",
			method:   http.MethodPost,
			path:     "/v1/organization/projects/proj_fixture/service_accounts/user_fixture/api_keys",
			args:     []string{"admin:organization:projects:service-accounts:api-keys", "create", "proj_fixture", "user_fixture", "--name", "Synthetic"},
			redirect: true,
		},
		{
			name:   "project key expiry update",
			method: http.MethodPost,
			path:   "/v1/organization/projects/proj_fixture/api_keys/key_fixture",
			args:   []string{"admin", "projects", "api-keys", "update", "proj_fixture", "key_fixture", "--expires-in-seconds", "120"},
		},
		{
			name:     "project key delete with redirect",
			method:   http.MethodDelete,
			path:     "/v1/organization/projects/proj_fixture/api_keys/key_fixture",
			args:     []string{"admin", "projects", "api-keys", "delete", "proj_fixture", "key_fixture"},
			redirect: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var writes, redirects atomic.Int32
			var redirectAddress atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != tc.method {
					t.Errorf("method = %s, want %s", r.Method, tc.method)
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-admin" {
					t.Error("missing synthetic admin authorization")
				}
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read request body: %v", err)
				}
				if tc.method == http.MethodDelete && (len(body) != 0 || r.ContentLength != 0) {
					t.Error("DELETE must stay bodyless")
				}
				if tc.redirect && tc.method == http.MethodPost && !strings.Contains(string(body), `"name":"Synthetic"`) {
					t.Error("redirect did not preserve the create request body")
				}
				if tc.redirect && r.URL.Path == tc.path {
					redirects.Add(1)
					redirectAddress.Store(r.RemoteAddr)
					w.Header().Set("Location", "/redirected")
					w.WriteHeader(http.StatusTemporaryRedirect)
					return
				}
				if tc.redirect {
					if r.URL.Path != "/redirected" || r.RemoteAddr == redirectAddress.Load() {
						t.Error("redirect did not reach the target over a fresh connection")
					}
					if r.Header.Get("Idempotency-Key") != "synthetic-request" {
						t.Error("redirect lost the explicit header")
					}
				} else if r.URL.Path != tc.path {
					t.Errorf("path = %s, want %s", r.URL.Path, tc.path)
				}
				writes.Add(1)
				connection, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Errorf("drop response: %v", err)
					return
				}
				connection.Close()
			}))
			defer server.Close()
			errorFormat := "text"
			if tc.adminKeyCreate {
				errorFormat = "json"
			}
			args := []string{"openai", "--base-url", server.URL + "/v1", "--format-error", errorFormat}
			if tc.redirect {
				args = append(args, "-H", "Idempotency-Key: synthetic-request")
			}
			result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"}, append(args, tc.args...)...)
			if tc.adminKeyCreate {
				assertAdminKeyCreateFailure(t, result, 1, "operation_outcome_unknown", "unknown", 0)
			} else if result.code != 1 || result.stdout != "" || !strings.Contains(result.stderr, "Check the key or service-account inventory") {
				t.Errorf("expected unconfirmed write and safe read guidance, got %+v", result)
			}
			if writes.Load() != 1 || tc.redirect && redirects.Load() != 1 {
				t.Errorf("expected a single write, got %d writes and %d redirects", writes.Load(), redirects.Load())
			}
		})
	}
}

func TestMainCredentialWriteRejectsRedirectToAnotherPort(t *testing.T) {
	var requests, targets atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targets.Add(1)
	}))
	defer target.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/next" {
			http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
			return
		}
		w.Header().Set("Location", target.URL+"/end?id=private-fixture")
		w.Header().Set("X-Should-Retry", "true")
		w.WriteHeader(http.StatusPermanentRedirect)
		_, _ = io.WriteString(w, "{}")
	}))
	defer source.Close()

	result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"},
		"openai", "--base-url", source.URL+"/v1", "--format-error", "text",
		"admin", "projects", "service-accounts", "create", "proj_fixture", "--name", "Synthetic")
	if result.code != 1 || result.stdout != "" || !strings.Contains(result.stderr, "Check the key or service-account inventory") ||
		strings.Contains(result.stderr, "private-fixture") {
		t.Errorf("expected safe recovery guidance for an unconfirmed write, got %+v", result)
	}
	if requests.Load() != 2 || targets.Load() != 0 {
		t.Errorf("got %d source requests and %d target requests, want 2 and 0", requests.Load(), targets.Load())
	}
}

func TestMainCredentialWriteKeepsConnectionGuidance(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(fileperms.PrivateTempDir(t), "undelivered.json")
	result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"},
		"openai", "--base-url", "http://"+address+"/v1", "--format-error", "json",
		"admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", path)
	assertAdminKeyCreateFailure(t, result, 1, "api_error", "not_sent", 0)
	if !strings.Contains(result.stderr, "Check your connection, proxy, and --base-url setting.") {
		t.Fatal("connection failure did not provide connection guidance")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("undispatched creation kept the file reservation: %v", err)
	}
}

// Use a fresh command tree and trust only the synthetic server's certificate.
func TestMainCredentialWriteHTTP2ResetProcess(t *testing.T) {
	mode := os.Getenv("OPENAI_CLI_TEST_CREDENTIAL_WRITE_HTTP2_RESET")
	if mode == "" {
		return
	}
	ctx, cancel := context.WithCancel(t.Context())
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.ProtoMajor != 2 || r.Method != http.MethodPost || r.URL.Path != "/v1/organization/admin_api_keys" {
			t.Errorf("unexpected fixture request: %s %s %s", r.Proto, r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-admin" {
			t.Error("missing synthetic admin authorization")
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Errorf("read fixture request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		status := http.StatusOK
		if mode == "unauthorized" {
			status = http.StatusUnauthorized
		}
		w.WriteHeader(status)
		if _, err := io.WriteString(w, `{"value":"synthetic-partial-secret`); err != nil {
			t.Errorf("write partial fixture response: %v", err)
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush partial fixture response: %v", err)
		}
		if mode == "cancel" {
			cancel()
			<-r.Context().Done()
			return
		}
		panic(http.ErrAbortHandler)
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	http.DefaultTransport = server.Client().Transport
	format := "json"
	if mode == "text" {
		format = "text"
	}
	code := app.Run(ctx, []string{
		"openai", "--base-url", server.URL + "/v1", "--format-error", format,
		"admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", "stdout", "--format", "json",
	}, commands.Command)
	cancel()
	server.Close()
	if count := requests.Load(); count != 1 {
		t.Errorf("expected one write, got %d", count)
	}
	if t.Failed() {
		return
	}
	os.Exit(code)
}

func TestMainCredentialWriteHTTP2Reset(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"text", "json", "cancel", "unauthorized"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			child := exec.CommandContext(ctx, binary, "-test.run=^TestMainCredentialWriteHTTP2ResetProcess$")
			child.Env = []string{
				"OPENAI_CLI_TEST_CREDENTIAL_WRITE_HTTP2_RESET=" + mode,
				"OPENAI_ADMIN_KEY=synthetic-admin",
			}
			if systemRoot, ok := os.LookupEnv("SystemRoot"); ok {
				child.Env = append(child.Env, "SystemRoot="+systemRoot)
			}
			var stdout, stderr bytes.Buffer
			child.Stdout, child.Stderr = &stdout, &stderr
			err := child.Run()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != 1 || stdout.Len() != 0 || strings.Contains(stderr.String(), "synthetic-partial-secret") {
				t.Fatalf("expected one failed write with no partial output, got %v, stdout=%q, stderr=%q", err, stdout.String(), stderr.String())
			}
			switch mode {
			case "text":
				if !strings.Contains(stderr.String(), "openai admin admin-api-keys list") {
					t.Errorf("missing inventory guidance: %q", stderr.String())
				}
			case "json":
				assertAdminKeyCreateFailure(t, mainDispatchResult{exit.ExitCode(), stdout.String(), stderr.String()}, 1, "operation_outcome_unknown", "unknown", -1)
			case "cancel":
				assertAdminKeyCreateFailure(t, mainDispatchResult{exit.ExitCode(), stdout.String(), stderr.String()}, 1, "operation_canceled", "unknown", -1)
			case "unauthorized":
				assertAdminKeyCreateFailure(t, mainDispatchResult{exit.ExitCode(), stdout.String(), stderr.String()}, 1, "api_error", "rejected", http.StatusUnauthorized)
			}
		})
	}
}

func TestMainCredentialWriteErrorAndReadRetry(t *testing.T) {
	var writes, reads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			writes.Add(1)
		} else if reads.Add(1) > 1 {
			io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
			return
		}
		w.Header().Set("x-should-retry", "true")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"message":"Synthetic unavailable","code":"synthetic_failure"}}`)
	}))
	defer server.Close()
	env := []string{"OPENAI_ADMIN_KEY=synthetic-admin"}
	args := []string{"openai", "--base-url", server.URL + "/v1", "--format", "json", "admin", "admin-api-keys"}
	result := runMainDispatchWithEnv(t, "bash", env, append(append([]string(nil), args...), "create", "--name", "Synthetic", "--secret-output", "stdout", "--format-error", "json")...)
	assertAdminKeyCreateFailure(t, result, 1, "operation_outcome_unknown", "unknown", http.StatusServiceUnavailable)
	if writes.Load() != 1 || strings.Contains(result.stderr, "Synthetic unavailable") || strings.Contains(result.stderr, "synthetic_failure") {
		t.Fatal("service failure must use one attempt and omit provider error text")
	}
	read := runMainDispatchWithEnv(t, "bash", env, append(args, "list")...)
	if read.code != 0 || read.stderr != "" || reads.Load() != 2 {
		t.Fatalf("safe inventory read should retry, got %+v (%d reads)", read, reads.Load())
	}
}
