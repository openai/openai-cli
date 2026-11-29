package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMainCredentialWriteDoesNotRetry(t *testing.T) {
	tests := []struct {
		name, method, path string
		args               []string
		redirect           bool
	}{
		{
			name:   "admin key",
			method: http.MethodPost,
			path:   "/v1/organization/admin_api_keys",
			args:   []string{"admin", "admin-api-keys", "create", "--name", "Synthetic"},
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
			args := []string{"openai", "--base-url", server.URL + "/v1", "--format-error", "text"}
			if tc.redirect {
				args = append(args, "-H", "Idempotency-Key: synthetic-request")
			}
			result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"}, append(args, tc.args...)...)
			if result.code != 1 || result.stdout != "" || !strings.Contains(result.stderr, "Check the key or service-account inventory") {
				t.Errorf("expected unconfirmed write and safe read guidance, got %+v", result)
			}
			if writes.Load() != 1 || tc.redirect && redirects.Load() != 1 {
				t.Errorf("expected a single write, got %d writes and %d redirects", writes.Load(), redirects.Load())
			}
		})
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
	result := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_ADMIN_KEY=synthetic-admin"},
		"openai", "--base-url", "http://"+address+"/v1", "--format-error", "text",
		"admin", "admin-api-keys", "create", "--name", "Synthetic")
	if result.code != 1 || result.stdout != "" || !strings.Contains(result.stderr, "Check your connection, proxy, and --base-url setting.") ||
		strings.Contains(result.stderr, "The API may have applied the credential write.") {
		t.Errorf("expected connection guidance, got %+v", result)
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
	result := runMainDispatchWithEnv(t, "bash", env, append(append([]string(nil), args...), "create", "--name", "Synthetic")...)
	var apiError map[string]any
	if result.code != 1 || result.stdout != "" || json.Unmarshal([]byte(result.stderr), &apiError) != nil ||
		apiError["code"] != "synthetic_failure" || writes.Load() != 1 {
		t.Fatalf("service failure should keep the structured error and one attempt, got %+v (%d writes)", result, writes.Load())
	}
	read := runMainDispatchWithEnv(t, "bash", env, append(args, "list")...)
	if read.code != 0 || read.stderr != "" || reads.Load() != 2 {
		t.Fatalf("safe inventory read should retry, got %+v (%d reads)", read, reads.Load())
	}
}
