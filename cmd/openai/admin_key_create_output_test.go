package main

import (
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
)

const fixtureAdminCreatePath = "/organization/admin_api_keys"
const fixtureAdminCreateOperation = "admin.admin-api-keys.create"
const fixtureAdminCreateSecret = "synthetic-admin-create-one-time-secret"
const fixtureAdminCreateResponse = `{
  "object": "organization.admin_api_key",
  "id": "key_fixture_created",
  "name": "Synthetic key name",
  "value": "` + fixtureAdminCreateSecret + `",
  "created_at": 1800000000,
  "expires_at": null,
  "future_field": {"preserve": true}
}`

func TestMainAdminKeyCreateRequiresExplicitDelivery(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	for _, route := range keyInventoryResources[0].routes {
		t.Run(strings.Join(route, " "), func(t *testing.T) {
			base := append([]string{"openai", "--format-error", "json"}, route...)
			args := append(base, "create", "--name", "Synthetic key name")
			failure := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
			assertAdminKeyCreateFailure(t, failure, 3, "invalid_arguments", "not_sent", 0)

			help := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), append(args, "--help")...)
			if help.code != 0 || !strings.Contains(help.stdout, "--secret-output") {
				t.Fatalf("help did not describe secret delivery: %+v", help)
			}
		})
	}
	if len(requests) != 0 {
		t.Fatalf("creation requests without a destination or from help: %d", len(requests))
	}
}

func TestMainAdminKeyCreateErrorMessages(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	for _, test := range []struct {
		flag, code, message string
	}{
		{"--invalid-option", "invalid_arguments", "Invalid Admin key creation options."},
		{"--secret-output=stdout", "request_input_invalid", "Could not prepare the Admin key request."},
	} {
		got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
			"openai", "--format", "json", "--format-error", "json", "admin", "admin-api-keys", "create", test.flag)
		assertAdminKeyCreateFailure(t, got, 3, test.code, "not_sent", 0)
		var diagnostic struct{ Message string }
		if err := json.Unmarshal([]byte(got.stderr), &diagnostic); err != nil || diagnostic.Message != test.message {
			t.Errorf("%s: want %q, got %s", test.flag, test.message, got.stderr)
		}
	}
	if len(requests) != 0 {
		t.Fatalf("invalid arguments sent %d requests", len(requests))
	}
}

func TestMainAdminKeyCreateRejectsIncompatibleOutput(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	for _, tc := range []struct {
		name, code string
		flags      []string
	}{
		{"stdout without format", "unsupported_format", []string{"--secret-output", "stdout"}},
		{"duplicate destination", "invalid_arguments", []string{"--secret-output", "stdout"}},
		{"interactive format", "unsupported_format", []string{"--format", "explore"}},
		{"transform", "invalid_arguments", []string{"--transform", "value"}},
		{"error transform", "invalid_arguments", []string{"--transform-error", "message"}},
		{"raw extraction", "invalid_arguments", []string{"--raw-output"}},
		{"debug", "invalid_arguments", []string{"--debug", "--debug-body"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"openai", "--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name"}
			path := filepath.Join(t.TempDir(), "not-created.json")
			if tc.name != "stdout without format" {
				args = append(args, "--secret-output", path)
			}
			failure := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), append(args, tc.flags...)...)
			assertAdminKeyCreateFailure(t, failure, 3, tc.code, "not_sent", 0)
			if _, err := os.Lstat(path); !os.IsNotExist(err) {
				t.Fatalf("created secret destination for rejected options: %v", err)
			}
		})
	}
	if len(requests) != 0 {
		t.Fatalf("creation requests with rejected options: %d", len(requests))
	}
}

func TestMainAdminKeyCreateDeliversToPrivateFile(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	path := filepath.Join(fileperms.PrivateTempDir(t), "secret response.json")
	args := []string{"openai", "--format", "json", "--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", path}
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
	if result.code != 0 || result.stderr != "" || strings.Contains(result.stdout, fixtureAdminCreateSecret) || strings.Contains(result.stdout, "Synthetic key name") {
		t.Fatalf("expected a nonsecret receipt: %+v", result)
	}
	var receipt struct {
		SchemaVersion int    `json:"schema_version"`
		Command       string `json:"command"`
		Result        struct {
			Kind            string `json:"kind"`
			Operation       string `json:"operation"`
			RemoteOutcome   string `json:"remote_outcome"`
			DeliveryOutcome string `json:"delivery_outcome"`
			ResourceIDs     []struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
			} `json:"resource_ids"`
			Destination struct {
				Kind string `json:"kind"`
				Path string `json:"path"`
			} `json:"destination"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &receipt); err != nil {
		t.Fatal(err)
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	resolvedPath := filepath.Join(parent, filepath.Base(path))
	delivery := receipt.Result
	if receipt.SchemaVersion != 1 || receipt.Command != fixtureAdminCreateOperation || delivery.Operation != fixtureAdminCreateOperation ||
		delivery.Kind != "secret_delivery" || delivery.RemoteOutcome != "succeeded" || delivery.DeliveryOutcome != "succeeded" ||
		len(delivery.ResourceIDs) != 1 || delivery.ResourceIDs[0].Kind != "admin_api_key" ||
		delivery.ResourceIDs[0].ID != "key_fixture_created" || delivery.Destination.Kind != "file" || delivery.Destination.Path != resolvedPath {
		t.Fatalf("invalid secret delivery receipt: %s", result.stdout)
	}
	request := globalFlagsOneRequest(t, requests)
	if request.method != http.MethodPost || request.path != fixtureAdminCreatePath || request.header.Get("Authorization") != "Bearer synthetic-inventory-admin-key" {
		t.Fatal("creation changed the endpoint or credential selection")
	}
	assertKeyInventoryJSON(t, request.body, []byte(`{"name":"Synthetic key name"}`))
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("secret destination is not a private regular file: %s", info.Mode())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assertKeyInventoryJSON(t, body, []byte(fixtureAdminCreateResponse))

	repeat := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
	assertAdminKeyCreateFailure(t, repeat, 1, "output_unavailable", "not_sent", 0)
	if len(requests) != 0 {
		t.Fatal("an occupied destination triggered another key creation")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(body) {
		t.Fatal("an occupied destination changed")
	}
}

func TestMainAdminKeyCreateMachineStdout(t *testing.T) {
	for _, tc := range []struct {
		route  []string
		format string
	}{
		{keyInventoryResources[0].routes[0], "json"},
		{keyInventoryResources[0].routes[1], "jsonl"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
			args := append([]string{"openai", "--format", tc.format}, tc.route...)
			args = append(args, "create", "--name", "Synthetic key name", "--expires-in-seconds", "120", "--secret-output", "stdout")
			// False flags and empty transforms do not enable diagnostics or extraction.
			args = append(args, "--debug=false", "--raw-output=false", "--transform=", "--transform-error=")
			result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), args...)
			if result.code != 0 || result.stderr != "" {
				t.Fatalf("explicit machine delivery failed: %+v", result)
			}
			assertKeyInventoryJSON(t, []byte(result.stdout), []byte(fixtureAdminCreateResponse))
			if tc.format == "jsonl" && (strings.Count(result.stdout, "\n") != 1 || !strings.HasSuffix(result.stdout, "\n")) {
				t.Fatal("JSONL secret delivery must emit one complete line")
			}
			assertKeyInventoryJSON(t, globalFlagsOneRequest(t, requests).body, []byte(`{"name":"Synthetic key name","expires_in_seconds":120}`))
		})
	}
}

func TestMainAdminKeyCreatePreservesStdinBody(t *testing.T) {
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	stdin := shellFileInput(t, []byte(`{"expires_in_seconds":null,"future_field":{"preserve":true}}`))
	result := runMainDispatchWithStdin(t, "bash", keyInventoryEnv(server), stdin,
		"openai", "--format", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", "stdout")
	if result.code != 0 || result.stderr != "" {
		t.Fatalf("stdin request failed: %+v", result)
	}
	assertKeyInventoryJSON(t, globalFlagsOneRequest(t, requests).body, []byte(`{"name":"Synthetic key name","expires_in_seconds":null,"future_field":{"preserve":true}}`))
}

func TestMainAdminKeyCreateDoesNotFollowRedirect(t *testing.T) {
	var original, redirected atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == fixtureAdminCreatePath {
			original.Add(1)
			w.Header().Set("Location", "/redirected/"+fixtureAdminCreateSecret)
			w.Header().Set("x-should-retry", "true")
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		redirected.Add(1)
		io.WriteString(w, fixtureAdminCreateResponse)
	}))
	t.Cleanup(server.Close)
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format", "json", "--format-error", "json", "-H", "Idempotency-Key: synthetic-write",
		"admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", "stdout")
	assertAdminKeyCreateFailure(t, result, 1, "operation_outcome_unknown", "unknown", -1)
	if original.Load() != 1 || redirected.Load() != 0 {
		t.Fatalf("requests fell outside the one-attempt policy: original=%d redirected=%d", original.Load(), redirected.Load())
	}
}

func TestMainAdminKeyCreateSanitizesRejectedResponse(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"error":{"message":"`+fixtureAdminCreateSecret+`","code":"synthetic-provider-error"}}`, http.StatusForbidden)
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format", "json", "--format-error", "json", "admin", "organization", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", "stdout")
	assertAdminKeyCreateFailure(t, result, 1, "api_error", "rejected", http.StatusForbidden)
	if strings.Contains(result.stderr, "synthetic-provider-error") {
		t.Fatal("CLI emitted a private provider error code")
	}
	globalFlagsOneRequest(t, requests)
}

func TestMainAdminKeyCreateRedactsReflectedCredentialsFromReceipt(t *testing.T) {
	const existingCredential = "synthetic-inventory-admin-key"
	response := strings.Replace(fixtureAdminCreateResponse, "key_fixture_created", "key_"+existingCredential, 1)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+existingCredential {
			t.Error("creation did not use the synthetic credential")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "req_"+existingCredential)
		io.WriteString(w, response)
	}))
	t.Cleanup(server.Close)
	path := filepath.Join(fileperms.PrivateTempDir(t), "secret.json")
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic key name", "--secret-output", path)
	if result.code != 0 || result.stderr != "" || strings.Contains(result.stdout, existingCredential) || strings.Contains(result.stdout, fixtureAdminCreateSecret) {
		t.Fatalf("receipt did not safely omit credential-bearing metadata: %+v", result)
	}
	if requests.Load() != 1 {
		t.Fatalf("creation sent %d requests", requests.Load())
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	assertKeyInventoryJSON(t, body, []byte(response))
}

// A negative status skips the optional status check. Zero means the API sent no status.
func assertAdminKeyCreateFailure(t *testing.T, result mainDispatchResult, exit int, code, outcome string, status int) {
	t.Helper()
	if result.code != exit || result.stdout != "" || strings.Contains(result.stderr, fixtureAdminCreateSecret) {
		t.Fatalf("expected exit %d with only a safe diagnostic, got %+v", exit, result)
	}
	var diagnostic struct {
		SchemaVersion int    `json:"schema_version"`
		Command       string `json:"command"`
		Operation     string `json:"operation"`
		Code          string `json:"code"`
		Outcome       string `json:"outcome"`
		HTTPStatus    int    `json:"http_status"`
	}
	if err := json.Unmarshal([]byte(result.stderr), &diagnostic); err != nil {
		t.Fatalf("invalid machine diagnostic: %v: %s", err, result.stderr)
	}
	if diagnostic.SchemaVersion != 1 || diagnostic.Command != fixtureAdminCreateOperation || diagnostic.Operation != fixtureAdminCreateOperation ||
		code != "" && diagnostic.Code != code || diagnostic.Outcome != outcome || status >= 0 && diagnostic.HTTPStatus != status {
		t.Fatalf("expected code %q, outcome %q and HTTP status %d, got %s", code, outcome, status, result.stderr)
	}
}

func TestMainAdminKeyCreateRejectsInvalidJSON(t *testing.T) {
	for _, body := range []string{
		strings.TrimSuffix(fixtureAdminCreateResponse, "}"),
		strings.Replace(fixtureAdminCreateResponse, "Synthetic key name", "Synthetic\xff", 1),
	} {
		server, requests := globalFlagsServer(t, body)
		result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
			"openai", "--format", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", "stdout")
		assertAdminKeyCreateFailure(t, result, 1, "invalid_response", "unknown", http.StatusOK)
		globalFlagsOneRequest(t, requests)
	}
}

func TestMainAdminKeyCreateTreatsMissingCreatedKeyAsUnknown(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"error":{"message":"The created key could not be found."}}`, http.StatusNotFound)
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", "stdout")
	assertAdminKeyCreateFailure(t, result, 1, "operation_outcome_unknown", "unknown", http.StatusNotFound)
	if !strings.Contains(result.stderr, "The CLI could not confirm whether the API created an Admin key.") || !strings.Contains(result.stderr, "openai admin admin-api-keys list") {
		t.Fatalf("missing Admin key outcome or inventory guidance: %s", result.stderr)
	}
	globalFlagsOneRequest(t, requests)
}

func TestMainAdminKeyCreateRejectsCredentialAsOutputPath(t *testing.T) {
	const existingCredential = "synthetic-inventory-admin-key"
	server, requests := globalFlagsServer(t, fixtureAdminCreateResponse)
	path := filepath.Join(t.TempDir(), existingCredential)
	result := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server),
		"openai", "--format-error", "json", "admin", "admin-api-keys", "create", "--name", "Synthetic", "--secret-output", path)
	assertAdminKeyCreateFailure(t, result, 3, "invalid_arguments", "not_sent", 0)
	if strings.Contains(result.stderr, existingCredential) || len(requests) != 0 {
		t.Fatal("a configured credential path was exposed or dispatched")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a rejected secret path should remain absent: %v", err)
	}
}
