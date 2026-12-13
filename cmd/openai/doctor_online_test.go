package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type doctorSourceResult struct {
	Source    string
	Empty     bool
	Overrides []string
}

type doctorReportResult struct {
	Offline bool
	Checks  []struct {
		Name, Status, Operation, Reason, Detail string
		HTTPStatus                              int `json:"http_status"`
	}
	Sources map[string]doctorSourceResult
}

func decodeDoctor(t *testing.T, got mainDispatchResult) doctorReportResult {
	t.Helper()
	var report doctorReportResult
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &report), got.stderr)
	require.GreaterOrEqual(t, len(report.Checks), 4)
	for i, name := range []string{"configuration", "api_credential", "transport", "network"} {
		require.Equal(t, name, report.Checks[i].Name)
	}
	return report
}

func TestMainDoctorOfflineNoRequestsOrWrites(t *testing.T) {
	server, requests := localUtilitiesRequestTrap(t)
	// authStatusEnvironment also checks that HOME stays empty at cleanup.
	env := append(doctorTransportEnv(t, server.URL+"/synthetic-private"), "OPENAI_MTLS_CLIENT_CERT_FILE=/synthetic-private",
		"OPENAI_CUSTOM_HEADERS=Authorization: Bearer synthetic-private\nOpenAI-Project: synthetic-private")
	for _, args := range [][]string{nil, {"--online=false", "--debug"}, {"--network"}} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "doctor", "--format=json"}, args...)...)
		require.Zero(t, got.code, got.stderr)
		assertAuthStatusPrivate(t, got, server.URL, "synthetic", doctorTransportKey)
		report := decodeDoctor(t, got)
		require.Len(t, report.Checks, 4)
		require.Equal(t, report.Checks[3].Status == "skipped", report.Offline)
		require.Equal(t, len(args) == 0 || args[0] != "--network", report.Offline)
		require.Equal(t, "environment:OPENAI_API_KEY", report.Sources["api_credential"].Source)
		require.Equal(t, []string{"environment:OPENAI_CUSTOM_HEADERS"}, report.Sources["api_credential"].Overrides)
		require.Equal(t, "environment:OPENAI_CUSTOM_HEADERS", report.Sources["project"].Source)
		require.Zero(t, requests.Load())
	}
}

func TestMainDoctorOnlineSourcesMatchRequest(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"object":"list","data":[{"id":"synthetic-private-model"}]}`)
	env := profileProcessEnvironment(t.TempDir())
	for _, args := range [][]string{
		{"profile", "create", "private-work"},
		{"profile", "set", "private-work", "--organization=org_private", "--project=proj_private"},
		{"profile", "activate", "private-work"},
	} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
		require.Zero(t, got.code, got.stderr)
	}
	env = append(env, "GOPROXY=off", "OPENAI_BASE_URL=not%valid", "OPENAI_PROFILE=private-work",
		"OPENAI_PROJECT_ID=proj_env", "OPENAI_ADMIN_KEY=synthetic-admin", "OPENAI_API_KEY=synthetic-env",
		"OPENAI_CUSTOM_HEADERS=OpenAI-Organization: org_env_header\nAuthorization: Bearer synthetic-inherited\nX-Fixture: synthetic-value")
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--profile=private-work", "doctor", "--online", "--debug",
		"--base-url="+server.URL+"/private-prefix/v1", "--format=json", "--project=proj_flag", "--api-key=synthetic-flag",
		"-H", "Authorization: Bearer synthetic-first", "-H", "authorization: Bearer synthetic-last", "-H", "OpenAI-Project: proj_header")
	require.Zero(t, got.code, got.stderr)
	require.Empty(t, got.stderr)
	assertAuthStatusPrivate(t, got, "synthetic", "private", "proj_", "org_", "not%valid", server.URL)
	report := decodeDoctor(t, got)
	require.False(t, report.Offline)
	require.Len(t, report.Checks, 5)
	require.Equal(t, "skipped", report.Checks[3].Status)
	online := report.Checks[4]
	require.Equal(t, "online", online.Name)
	require.Equal(t, "ok", online.Status)
	require.Equal(t, "listed", online.Reason)
	require.Equal(t, 200, online.HTTPStatus)
	require.Equal(t, "GET /models", online.Operation)
	for _, limitation := range []string{"Other permissions", "inference", "quota", "service health", "untested"} {
		require.Contains(t, online.Detail, limitation)
	}
	require.Equal(t, map[string]doctorSourceResult{
		"profile":        {Source: "flag:--profile", Overrides: []string{"environment:OPENAI_PROFILE"}},
		"base_url":       {Source: "flag:--base-url", Overrides: []string{"environment:OPENAI_BASE_URL"}},
		"api_credential": {Source: "flag:--header", Overrides: []string{"flag:--api-key", "environment:OPENAI_API_KEY", "environment:OPENAI_CUSTOM_HEADERS"}},
		"project":        {Source: "flag:--header", Overrides: []string{"flag:--project", "environment:OPENAI_PROJECT_ID", "profile"}},
		"organization":   {Source: "profile", Overrides: []string{"environment:OPENAI_CUSTOM_HEADERS"}},
	}, report.Sources)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, "GET", req.method)
	require.Equal(t, "/private-prefix/v1/models", req.path)
	require.Empty(t, req.body)
	require.Equal(t, "Bearer synthetic-last", req.header.Get("Authorization"))
	require.Equal(t, "org_private", req.header.Get("OpenAI-Organization"))
	require.Equal(t, "proj_header", req.header.Get("OpenAI-Project"))
	require.Equal(t, "synthetic-value", req.header.Get("X-Fixture"))
	require.Equal(t, "openai doctor", req.header.Get("X-Stainless-CLI-Command"))

	got = runMainDispatchWithEnv(t, "bash", env, "openai", "doctor", "--online", "--profile=", "--api-key=", "--project=", "--base-url="+server.URL, "--format=json")
	require.Zero(t, got.code, got.stderr)
	report = decodeDoctor(t, got)
	require.True(t, report.Sources["profile"].Empty)
	require.True(t, report.Sources["project"].Empty)
	require.Equal(t, "environment:OPENAI_CUSTOM_HEADERS", report.Sources["api_credential"].Source)
	req = globalFlagsOneRequest(t, requests)
	require.Equal(t, "Bearer synthetic-inherited", req.header.Get("Authorization"))
	require.Empty(t, req.header.Get("OpenAI-Project"))
	require.Equal(t, "org_env_header", req.header.Get("OpenAI-Organization"))
}

func TestMainDoctorOnlineRequiresSafeConfiguration(t *testing.T) {
	server, requests := localUtilitiesRequestTrap(t)
	env := doctorTransportEnv(t, server.URL)
	for _, args := range [][]string{
		{"--network"}, {"--base-url=http://synthetic-private.invalid/"},
		{"--base-url=" + server.URL + "/?token=synthetic-private"},
		{"--base-url=" + strings.Replace(server.URL, "//", "//user:synthetic-private@", 1)},
		{"--base-url=" + server.URL + "/" + doctorTransportKey},
		{"--base-url=https://" + doctorTransportKey + ".invalid/"},
		{"-H", "X-HTTP-Method-Override: DELETE"}, {"--mtls-client-key-file=/synthetic-private"},
	} {
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai", "doctor", "--online", "--format=json"}, args...)...)
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.NotEmpty(t, doctorDiagnostic(t, "json", got.stderr))
		assertAuthStatusPrivate(t, got, "synthetic", server.URL)
	}
	for _, setting := range []string{"OPENAI_API_KEY=    ", "OPENAI_CUSTOM_HEADERS=Invalid Header: synthetic-private", "OPENAI_CUSTOM_HEADERS=X_HTTP_METHOD_OVERRIDE: POST"} {
		got := runMainDispatchWithEnv(t, "bash", append(env, setting), "openai", "doctor", "--online", "--format=json")
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.NotEmpty(t, doctorDiagnostic(t, "json", got.stderr))
		assertAuthStatusPrivate(t, got, "synthetic", server.URL)
	}
	for _, flag := range []string{"--api-key=", "--header=Authorization:"} {
		got := runMainDispatchWithEnv(t, "bash", env, "openai", "doctor", "--online", "--format=json", flag)
		require.Equal(t, 1, got.code)
		report := decodeDoctor(t, got)
		require.Len(t, report.Checks, 5)
		require.Equal(t, "skipped", report.Checks[4].Status)
		require.Equal(t, "not_configured", report.Checks[4].Reason)
		require.True(t, report.Sources["api_credential"].Empty)
		assertAuthStatusPrivate(t, got, "synthetic", server.URL)
	}
	require.Zero(t, requests.Load())
}

func TestMainDoctorOnlineHTTPResults(t *testing.T) {
	for _, tc := range []struct {
		code             int
		reason, guidance string
	}{
		{401, "authentication", "OPENAI_API_KEY"}, {403, "denied", "model read access"},
		{404, "unsupported", "base URL path"}, {405, "unsupported", "endpoint documentation"},
		{429, "rate_limit_or_quota", "Cause unknown"}, {503, "server", "Retry later"}, {204, "inconclusive", "Unexpected status"},
	} {
		t.Run(http.StatusText(tc.code), func(t *testing.T) {
			body := `{"error":{"message":"synthetic-private\u001b[31m","code":"synthetic-private"}}`
			if tc.code == 204 {
				body = ""
			}
			server, requests := globalFlagsServer(t, body, tc.code)
			got := runMainDispatchWithEnv(t, "bash", doctorTransportEnv(t, server.URL), "openai", "doctor", "--online", "--debug", "--format=json")
			assertDoctorTransport(t, got, tc.reason, tc.code, server.URL)
			require.Contains(t, decodeDoctor(t, got).Checks[4].Detail, tc.guidance)
			require.Equal(t, "/models", globalFlagsOneRequest(t, requests).path)
		})
	}
}

func TestMainDoctorOnlineAmbiguous401(t *testing.T) {
	const project = "proj_synthetic_missing"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer "+doctorTransportKey {
			t.Error("expected GET /models with the same synthetic credential")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.Header.Get("OpenAI-Project") {
		case "":
			_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
		case project:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"message":"synthetic-private","code":"invalid_api_key"}}`)
		default:
			t.Error("unexpected project")
		}
	}))
	defer server.Close()

	env := doctorTransportEnv(t, server.URL)
	args := []string{"openai", "doctor", "--online", "--debug", "--format=json"}
	got := runMainDispatchWithEnv(t, "bash", env, args...)
	assertDoctorTransport(t, got, "", http.StatusOK, server.URL)

	got = runMainDispatchWithEnv(t, "bash", env, append(args, "--project="+project)...)
	assertDoctorTransport(t, got, "authentication", http.StatusUnauthorized, server.URL, project, "invalid_api_key")
	report := decodeDoctor(t, got)
	require.Len(t, report.Checks, 5)
	require.Equal(t, "flag:--project", report.Sources["project"].Source)
	require.Equal(t, "GET /models (HTTP 401). Cause unknown. Review the credential source (OPENAI_API_KEY), the selected organization and project, and any applicable access or IP policies.", report.Checks[4].Detail)
	require.JSONEq(t, `{"message":"Doctor could not confirm model listing. Review the online check."}`, got.stderr)
}

func TestMainDoctorOnlineAmbiguous429(t *testing.T) {
	for name, body := range map[string]string{
		"empty":      "",
		"rate limit": `{"error":{"code":"rate_limit_exceeded","message":"synthetic-private"}}`,
		"quota":      `{"error":{"code":"insufficient_quota","message":"synthetic-private"}}`,
		"spend":      `{"error":{"code":"project_spend_limit_exceeded","message":"synthetic-private\u001b[31m"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, body, http.StatusTooManyRequests)
			got := runMainDispatchWithEnv(t, "bash", doctorTransportEnv(t, server.URL), "openai", "doctor", "--online", "--debug", "--format=json")
			assertDoctorTransport(t, got, "rate_limit_or_quota", http.StatusTooManyRequests, server.URL)
			report := decodeDoctor(t, got)
			require.Len(t, report.Checks, 5)
			require.Equal(t, "GET /models (HTTP 429). Cause unknown. Check rate limits, remaining quota, and spend limits before retrying.", report.Checks[4].Detail)
			require.JSONEq(t, `{"message":"Doctor could not confirm model listing. Review the online check."}`, got.stderr)
			require.Equal(t, "/models", globalFlagsOneRequest(t, requests).path)
		})
	}
}

func TestMainDoctorOnlineRejectsFalseSuccess(t *testing.T) {
	for name, body := range map[string]string{
		"login": "<html>synthetic-private login</html>", "malformed": `{"object":"list","data":[`,
		"error": `{"error":{"message":"synthetic-private"}}`, "missing object": `{"data":[]}`,
		"wrong object": `{"object":"page","data":[]}`, "null": `{"object":"list","data":null}`,
		"wrong array": `{"object":"list","data":[null]}`, "trailing": `{"object":"list","data":[]}{}`,
		"other resource": `{"object":"list","data":[{"id":"abc","object":"assistant"}]}`,
		"duplicate key":  `{"object":"list","data":null,"d\u0061ta":[]}`,
		"mixed error":    `{"object":"list","data":[],"error":"synthetic-private"}`,
		"over budget":    `{"object":"list","data":[]}` + strings.Repeat(" ", 1<<20),
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-Id", "synthetic-private")
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", doctorTransportEnv(t, server.URL), "openai", "doctor", "--format=json", "--online", "--debug")
			assertDoctorTransport(t, got, "inconclusive", 200, server.URL)
		})
	}
}

func TestMainDoctorOnlineTimeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
			t.Error("server did not observe timeout")
		}
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "bash", doctorTransportEnv(t, server.URL), "openai", "doctor", "--online", "--format=json")
	assertDoctorTransport(t, got, "timeout", 200, server.URL)
}
