package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainAPIKeyExpiryPolicy(t *testing.T) {
	const (
		org         = "admin api-key-expiry-policy retrieve"
		project     = "admin projects api-key-expiry-policy retrieve --project-id proj_example"
		orgPath     = "/organization/api_key_expiry_policy"
		projectPath = "/organization/projects/proj_example/api_key_expiry_policy"
		uncapped    = `{"object":"organization.api_key_expiry_policy","max_expiry_seconds":null}`
		inherited   = `{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":{"value":604800,"source":"organization"}}`
	)
	for _, tc := range []struct {
		name, command, path, body, want string
	}{
		{"organization", org, orgPath, `{"object":"organization.api_key_expiry_policy","max_expiry_seconds":604800}`,
			"Organization limit: 7d (604800 seconds)"},
		{"no organization limit", org, orgPath, uncapped, "Organization limit: None"},
		{"inherited", project, projectPath, inherited,
			"Key expiration: Required\nMaximum interval: 7d (604800 seconds)\nSource: organization\nSaved project limit: None"},
		{"shorter organization limit", project, projectPath, `{"object":"project.api_key_expiry_policy","max_expiry_seconds":864000,"effective_max_expiry_seconds":{"value":604800,"source":"organization"}}`,
			"Key expiration: Required\nMaximum interval: 7d (604800 seconds)\nSource: organization\nSaved project limit: 10d (864000 seconds)"},
		{"project limit", project, projectPath, `{"object":"project.api_key_expiry_policy","max_expiry_seconds":3600,"effective_max_expiry_seconds":{"value":3600,"source":"project"}}`,
			"Key expiration: Required\nMaximum interval: 1h (3600 seconds)\nSource: project\nSaved project limit: 1h (3600 seconds)"},
		{"optional", project, projectPath, `{"object":"project.api_key_expiry_policy","max_expiry_seconds":null,"effective_max_expiry_seconds":null}`,
			"Key expiration: Optional\nSaved project limit: None"},
		{"organization JSON", org + " --format json", orgPath, uncapped, uncapped},
		{"project JSON", project + " --format json", projectPath, inherited, inherited},
		{"extract", project + " --transform effective_max_expiry_seconds.value", projectPath, inherited, "604800"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, tc.path, r.URL.RequestURI())
				if r.Header.Get("Authorization") != "Bearer synthetic-inventory-admin-key" {
					t.Error("expected the admin credential")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), strings.Fields("openai "+tc.command)...)
			require.Zero(t, got.code, got.stderr)
			require.EqualValues(t, 1, calls.Load())
			if strings.HasSuffix(tc.command, " --format json") {
				require.JSONEq(t, tc.want, got.stdout)
			} else {
				require.Equal(t, tc.want, strings.TrimSpace(got.stdout))
			}
		})
	}
}

func TestMainAPIKeyExpiryPolicyForbidden(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"message":"Access denied"}}`)
	}))
	defer server.Close()
	for _, command := range []string{
		"openai admin api-key-expiry-policy retrieve",
		"openai admin projects api-key-expiry-policy retrieve --project-id proj_example",
	} {
		got := runMainDispatchWithEnv(t, "bash", keyInventoryEnv(server), strings.Fields(command)...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.NotEmpty(t, got.stderr)
	}
}
