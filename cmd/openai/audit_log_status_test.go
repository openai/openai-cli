package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAuditLogStatus(t *testing.T) {
	const enabled = `{"object":"organization.audit_log_settings","enabled":true}`
	const disabled = `{"object":"organization.audit_log_settings","enabled":false}`
	for _, tc := range []struct {
		name, args, response, output string
	}{
		{"enabled", "admin audit-logs status", enabled, "enabled"},
		{"disabled", "admin audit-logs status --format text", disabled, "disabled"},
		{"additional field", "admin audit-logs status", `{"object":"organization.audit_log_settings","enabled":true,"future":42}`, "enabled"},
		{"json enabled", "admin audit-logs status --format json", enabled, enabled},
		{"json disabled", "admin audit-logs status --format json", disabled, disabled},
		{"nested", "admin organization audit-logs status --format raw", disabled, disabled},
		{"legacy", "admin:organization:audit-logs status --transform enabled --raw-output", disabled, "false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/organization/audit_log_settings" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
				}
				if !slices.Equal(r.Header.Values("Authorization"), []string{"Bearer synthetic-admin-key"}) {
					t.Error("request must use only the Admin API key")
				}
				if data, err := io.ReadAll(r.Body); err != nil || len(data) != 0 {
					t.Error("expected an empty request body")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.response)
			}))
			defer server.Close()
			result := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1/",
				"OPENAI_ADMIN_KEY=synthetic-admin-key",
				"OPENAI_API_KEY=synthetic-project-key",
			}, append([]string{"openai"}, strings.Fields(tc.args)...)...)
			if result.code != 0 || requests.Load() != 1 {
				t.Fatalf("code=%d requests=%d stderr=%s", result.code, requests.Load(), result.stderr)
			}
			got := strings.TrimSpace(result.stdout)
			if strings.HasPrefix(tc.output, "{") {
				require.JSONEq(t, tc.output, got)
				return
			}
			if got != tc.output {
				t.Fatalf("got %q, want %q", got, tc.output)
			}
		})
	}
}

func TestAuditLogStatusUnavailable(t *testing.T) {
	const prefix = `{"object":"organization.audit_log_settings",`
	for _, tc := range []struct {
		name string
		code int
		body string
	}{
		{"pending", 202, prefix + `"enabled":false}`},
		{"redirect", 302, prefix + `"enabled":false}`},
		{"permission", 403, `{"error":{"message":"Missing permission","type":"permission_denied"}}`},
		{"unavailable", 503, `{"error":{"message":"Status unavailable","code":"audit_log_settings_unavailable"}}`},
		{"missing", 200, `{"object":"organization.audit_log_settings"}`},
		{"null", 200, prefix + `"enabled":null}`},
		{"string", 200, prefix + `"enabled":"false"}`},
		{"number", 200, prefix + `"enabled":0}`},
		{"duplicate", 200, prefix + `"enabled":false,"enabled":true}`},
		{"error", 200, prefix + `"enabled":false,"error":{"message":"synthetic-secret"}}`},
		{"wrong object", 200, `{"object":"organization","enabled":false}`},
		{"invalid JSON", 200, prefix + `"enabled":false} trailing`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("x-should-retry", "false")
				if tc.code == http.StatusFound {
					if r.URL.Path == "/other" {
						_, _ = io.WriteString(w, tc.body)
						return
					}
					w.Header().Set("Location", "/other")
				}
				w.WriteHeader(tc.code)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			for _, format := range []string{"text", "json", "raw"} {
				result := runMainDispatchWithEnv(t, "bash", []string{
					"OPENAI_BASE_URL=" + server.URL + "/v1/",
					"OPENAI_ADMIN_KEY=synthetic-admin-key",
				}, "openai", "admin", "audit-logs", "status", "--format", format)
				if result.code == 0 || result.stdout != "" || result.stderr == "" ||
					strings.Contains(result.stderr, "disabled") || strings.Contains(result.stderr, "synthetic-") {
					t.Errorf("%s: code=%d stdout=%q stderr=%q", format, result.code, result.stdout, result.stderr)
				}
			}
			require.Equal(t, int32(3), requests.Load())
		})
	}
}

func TestAuditLogStatusRequiresAdminKey(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("project key sent to the organization settings endpoint")
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	result := runMainDispatchWithEnv(t, "bash", []string{
		"OPENAI_BASE_URL=" + server.URL + "/v1/",
		"OPENAI_API_KEY=synthetic-project-key",
	}, "openai", "admin", "audit-logs", "status")
	require.NotZero(t, result.code)
	require.Empty(t, result.stdout)
	require.Equal(t, int32(1), requests.Load())
}
