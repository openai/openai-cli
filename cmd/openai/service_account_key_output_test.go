package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/testutil/fileperms"
	"github.com/tidwall/gjson"
)

const serviceKeyFixture = `{"id":"key_fixture","value":"synthetic-service-secret","future_field":{"preserve":true}}`
const serviceAccountFixture = `{"id":"user_fixture","api_key":` + serviceKeyFixture + `}`

func TestMainServiceAccountKeyOutput(t *testing.T) {
	for _, tc := range []struct {
		operation, path, response, body string
		args                            []string
	}{
		{"projects.service-accounts.create", "/organization/projects/proj_fixture/service_accounts", serviceAccountFixture,
			`{"name":"Synthetic","expires_in_seconds":86400}`,
			[]string{"projects", "service-accounts", "create", "proj_fixture", "--name", "Synthetic"}},
		{"projects.service-accounts.api-keys.create", "/organization/projects/proj_fixture/service_accounts/user_fixture/api_keys", serviceKeyFixture,
			`{"scopes":["api.all.read"],"expires_in_seconds":86400}`,
			[]string{"admin:organization:projects:service-accounts:api-keys", "create", "proj_fixture", "user_fixture", "--scope", "api.all.read"}},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			server, requests := globalFlagsServer(t, tc.response)
			path := filepath.Join(fileperms.PrivateTempDir(t), "private key.json")
			args := append([]string{"openai", "--format", "json"}, tc.args...)
			args = append(args, "--expires-in-seconds", "86400", "--secret-output", path)
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
			if got.code != 0 || got.stderr != "" || strings.Contains(got.stdout, "synthetic-service-secret") || !json.Valid([]byte(got.stdout)) ||
				gjson.Get(got.stdout, "command").String() != tc.operation || gjson.Get(got.stdout, "result.operation").String() != tc.operation ||
				gjson.Get(got.stdout, "result.resource_ids.0.id").String() != "key_fixture" || gjson.Get(got.stdout, "result.resource_ids.0.kind").String() != "project_api_key" {
				t.Fatalf("bad receipt: %+v", got)
			}
			req := globalFlagsOneRequest(t, requests)
			if req.method != "POST" || req.path != tc.path || req.header.Get("Authorization") != "Bearer synthetic-inventory-admin-key" {
				t.Fatalf("unexpected request: %+v", req)
			}
			assertKeyInventoryJSON(t, req.body, []byte(tc.body))
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
				t.Fatalf("bad destination: %v %v", info, err)
			}
			repeat := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
			if repeat.code != 1 || len(requests) != 0 || gjson.Get(repeat.stderr, "outcome").String() != "not_sent" {
				t.Fatalf("reused output file: %+v", repeat)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertKeyInventoryJSON(t, data, []byte(tc.response))
			args = append([]string{"openai", "--format", "jsonl"}, tc.args...)
			args = append(args, "--secret-output", "stdout")
			raw := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
			if raw.code != 0 || raw.stdout != tc.response+"\n" || raw.stderr != "" {
				t.Fatalf("expected one secret record: %+v", raw)
			}
			globalFlagsOneRequest(t, requests)
		})
	}
}

func TestMainServiceAccountKeyPreflight(t *testing.T) {
	server, requests := globalFlagsServer(t, serviceAccountFixture)
	for _, tc := range []struct {
		name, stdin string
		args        []string
	}{
		{"debug", "", []string{"--debug"}},
		{"transform", "", []string{"--transform", "api_key.value"}},
		{"extra argument", "", []string{"extra"}},
		{"keyless flag", "", []string{"--create-service-account-only=true"}},
		{"keyless stdin", "create_service_account_only: true\n", nil},
		{"duplicate output", "", []string{"--secret-output", "stdout"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"openai", "--format", "json", "admin", "projects", "service-accounts", "create", "--project-id", "proj_fixture", "--name", "Synthetic", "--secret-output", "stdout"}
			var stdin *os.File
			if tc.stdin != "" {
				stdin = shellFileInput(t, []byte(tc.stdin))
			}
			got := runMainDispatchWithStdin(t, "bash", keyInventoryEnv(server), stdin, append(args, tc.args...)...)
			if got.code != 3 || got.stdout != "" || gjson.Get(got.stderr, "outcome").String() != "not_sent" || len(requests) != 0 {
				t.Fatalf("bad preflight: %+v", got)
			}
		})
	}
}

func TestMainServiceAccountKeyUnknownOutcome(t *testing.T) {
	for _, mode := range []string{"redirect", "lost response", "missing nested secret", "server error"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				_, _ = io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("x-should-retry", "true")
				switch mode {
				case "redirect":
					http.Redirect(w, r, "/synthetic-service-secret", http.StatusTemporaryRedirect)
				case "lost response":
					conn, _, err := w.(http.Hijacker).Hijack()
					if err != nil {
						t.Error(err)
						return
					}
					conn.Close()
				case "missing nested secret":
					io.WriteString(w, serviceKeyFixture)
				case "server error":
					w.WriteHeader(http.StatusInternalServerError)
					io.WriteString(w, `{"error":{"message":"synthetic-service-secret"}}`)
				}
			}))
			t.Cleanup(server.Close)
			result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), "openai", "--format", "json", "--header", "Idempotency-Key: synthetic-token", "admin", "organization", "projects", "service-accounts", "create", "proj_fixture", "--name", "Synthetic", "--secret-output", "stdout")
			if result.code != 1 || result.stdout != "" || strings.Contains(result.stderr, "synthetic-service-secret") || gjson.Get(result.stderr, "outcome").String() != "unknown" ||
				!strings.Contains(result.stderr, "service-accounts list") || calls.Load() != 1 {
				t.Fatalf("ambiguous write: calls=%d %+v", calls.Load(), result)
			}
		})
	}
}

func TestMainServiceAccountKeyReceiptCredentials(t *testing.T) {
	const secret = "syntheticPrivateToken"
	basic := base64.StdEncoding.EncodeToString([]byte("syntheticUser:" + secret))
	for _, mode := range []string{"basic", "query", "custom header"} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			response := strings.Replace(serviceAccountFixture, "key_fixture", "key_"+secret, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Request-ID", "req_"+secret)
				io.WriteString(w, response)
			}))
			t.Cleanup(server.Close)
			args := []string{"openai", "--format", "json"}
			env := keyInventoryEnv(server)
			switch mode {
			case "basic":
				args = append(args, "-H", "Authorization: Basic "+basic)
			case "query":
				args = append(args, "--base-url", server.URL+"/?token="+secret)
			case "custom header":
				env = append(env, "OPENAI_CUSTOM_HEADERS=X-API-Key: "+secret)
			}
			args = append(args, "projects", "service-accounts", "create", "proj_fixture", "--name", "Synthetic", "--secret-output")
			dir := fileperms.PrivateTempDir(t)
			bad := filepath.Join(dir, "private-"+secret+".json")
			rejected := runMainDispatchWithEnv(t, "bash", env, append(args, bad)...)
			if rejected.code != 3 || rejected.stdout != "" || strings.Contains(rejected.stderr, secret) || requests.Load() != 0 || gjson.Get(rejected.stderr, "outcome").String() != "not_sent" {
				t.Fatalf("unsafe path exposed or dispatched: %+v", rejected)
			}
			if _, err := os.Stat(bad); !os.IsNotExist(err) {
				t.Fatalf("unsafe path was reserved: %v", err)
			}
			path := filepath.Join(dir, "key.json")
			got := runMainDispatchWithEnv(t, "bash", env, append(args, path)...)
			if got.code != 0 || got.stderr != "" || strings.Contains(got.stdout, secret) || strings.Contains(got.stdout, "synthetic-service-secret") || requests.Load() != 1 ||
				gjson.Get(got.stdout, "result.resource_ids").Raw != "[]" || gjson.Get(got.stdout, "result.request_id").Raw != "null" {
				t.Fatalf("reflected credential in receipt: %+v", got)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			assertKeyInventoryJSON(t, body, []byte(response))
		})
	}
}
