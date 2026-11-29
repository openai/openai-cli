package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainReadableLocalTimestamps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("This test selects time zones through the Unix TZ environment.")
	}
	const user = `{"object":"organization.user","id":"user_fixture","name":"Synthetic","email":"user@example.invalid","role":"owner","added_at":1781135168,"created":1772963999,"api_key_last_used_at":-2717640060,"user":{"object":"user","id":"user_fixture","banned_at":1772964000},"metadata":{"added_at":1781135168,"created_at":1781135168},"counter":9007199254740993}`
	const model = `{"object":"model","id":"model_fixture","created":1781135168,"owned_by":"synthetic","shutdown_date":"2026-06-11"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasPrefix(req.URL.Path, "/organization/") && req.Header.Get("Authorization") != "Bearer synthetic-sdk1613-key" {
			t.Error("fixture did not receive the synthetic admin key")
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.URL.Path {
		case "/organization/users/user_fixture":
			_, _ = io.WriteString(w, user)
		case "/organization/users":
			_, _ = io.WriteString(w, `{"object":"list","data":[`+user+`],"has_more":false}`)
		case "/models/model_fixture":
			_, _ = io.WriteString(w, model)
		default:
			t.Errorf("unexpected fixture route %q", req.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	common := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=synthetic-sdk1613-key", "OPENAI_API_KEY=synthetic-sdk1613-key"}
	for _, tc := range []struct {
		name, timezone, all, time, lang, added, shutdown string
	}{
		{"US locale", "America/Los_Angeles", "en_US.UTF-8", "en_GB.UTF-8", "C", "06/10/2026 04:46:08 PM -07:00", "06/11/2026"},
		{"British locale", "Asia/Kolkata", "", "en_GB.UTF-8", "en_US.UTF-8", "11/06/2026 05:16:08 +05:30", "11/06/2026"},
		{"ISO fallback", "UTC", "C", "en_GB.UTF-8", "en_US.UTF-8", "2026-06-10T23:46:08Z", "2026-06-11"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := append(append([]string(nil), common...), "TZ="+tc.timezone, "LC_ALL="+tc.all, "LC_TIME="+tc.time, "LANG="+tc.lang)
			for _, args := range [][]string{
				{"admin", "users", "retrieve", "user_fixture"},
				{"--format", "text", "admin", "users", "list"},
			} {
				got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				require.Contains(t, got.stdout, "Added at: "+tc.added+"\n")
				require.Contains(t, got.stdout, "  Added at: 1781135168\n")
				require.Contains(t, got.stdout, "Counter: 9007199254740993\n")
				if tc.timezone == "America/Los_Angeles" {
					require.Contains(t, got.stdout, "Created: 03/08/2026 01:59:59 AM -08:00\n")
					require.Contains(t, got.stdout, "  Banned at: 03/08/2026 03:00:00 AM -07:00\n")
					require.Contains(t, got.stdout, "11/18/1883 12:06:02 PM -07:52:58\n")
				}
			}
			got := runMainDispatchWithEnv(t, "bash", env, "openai", "--format", "json", "admin", "users", "retrieve", "user_fixture")
			require.Zero(t, got.code, got.stderr)
			require.Empty(t, got.stderr)
			var value map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(got.stdout), &value))
			require.Equal(t, "1781135168", string(value["added_at"]))
			require.Equal(t, "-2717640060", string(value["api_key_last_used_at"]))
			require.Equal(t, "9007199254740993", string(value["counter"]))
			// Raw output compares the original payload byte for byte.
			raw := runMainDispatchWithEnv(t, "bash", env, "openai", "--format", "raw", "admin", "users", "retrieve", "user_fixture")
			require.Zero(t, raw.code, raw.stderr)
			require.Equal(t, user, strings.TrimSuffix(raw.stdout, "\n"))
			extracted := runMainDispatchWithEnv(t, "bash", env, "openai", "--transform", "added_at", "admin", "users", "retrieve", "user_fixture")
			require.Zero(t, extracted.code, extracted.stderr)
			require.Equal(t, "1781135168", strings.TrimSpace(extracted.stdout))
			calendar := runMainDispatchWithEnv(t, "bash", env, "openai", "models", "retrieve", "model_fixture")
			require.Zero(t, calendar.code, calendar.stderr)
			require.Contains(t, calendar.stdout, "Shutdown date: "+tc.shutdown+"\n")
			modelJSON := runMainDispatchWithEnv(t, "bash", env, "openai", "--format", "json", "models", "retrieve", "model_fixture")
			require.Zero(t, modelJSON.code, modelJSON.stderr)
			require.JSONEq(t, model, modelJSON.stdout)
		})
	}
}
