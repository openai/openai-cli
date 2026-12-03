package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideosListNotFound(t *testing.T) {
	const detail = `{"message":"fixture message","code":"not_found","extra":"preserved"}`
	for _, tc := range []struct {
		name, path string
		args       []string
	}{
		{"list", "/v1/videos", []string{"videos", "list"}},
		{"retrieve", "/v1/videos/video_fixture", []string{"videos", "retrieve", "video_fixture"}},
		{"json", "/v1/videos", []string{"videos", "list", "--format-error", "json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != tc.path {
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.RequestURI())
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Request-ID", "req_video_fixture")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"error":`+detail+`}`)
			}))
			t.Cleanup(server.Close)
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=fixture",
			}, append([]string{"openai"}, tc.args...)...)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			if tc.name == "json" {
				require.JSONEq(t, detail, got.stderr)
				return
			}
			require.Contains(t, got.stderr, "HTTP 404: Not Found.")
			require.Contains(t, got.stderr, "Request ID: req_video_fixture")
			require.NotContains(t, got.stderr, "retired")
			if tc.name == "retrieve" {
				require.Contains(t, got.stderr, "Check the resource or model ID")
			} else {
				require.Contains(t, got.stderr, "Could not list videos at the configured endpoint.")
				require.NotContains(t, got.stderr, "model ID")
			}
		})
	}
}

func TestVideosListRetirementHelp(t *testing.T) {
	group := runMainDispatch(t, "bash", "openai", "videos", "--help")
	require.Zero(t, group.code)
	require.Contains(t, group.stdout, "List project videos (legacy endpoint).")
	for _, args := range [][]string{{"videos", "list", "--help"}, {"help", "--all", "videos", "list"}} {
		got := runMainDispatch(t, "bash", append([]string{"openai"}, args...)...)
		require.Zero(t, got.code)
		require.Empty(t, got.stderr)
		help := strings.Join(strings.Fields(got.stdout), " ")
		require.Contains(t, help, "The legacy Videos API was retired on September 24, 2026.")
		require.Contains(t, help, "https://developers.openai.com/api/docs/deprecations")
		require.Contains(t, help, "--limit")
	}
}
