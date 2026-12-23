package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainProjectRateLimitCommands(t *testing.T) {
	const record = `{"id":"rl_example","object":"project.rate_limit","model":"demo","max_tokens_per_1_minute":20,"max_tokens_per_1_day":9007199254740993,"batch_1_day_max_input_tokens":45,"future":"kept"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer sk-fake-spend-admin" {
			t.Error("request did not use the admin credential")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /organization/projects/proj_example/rate_limits":
			io.WriteString(w, `{"object":"list","data":[`+record+`],"has_more":false}`)
		case "POST /organization/projects/proj_example/rate_limits/rl_example":
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != `{"max_tokens_per_1_day":0}` {
				t.Errorf("unexpected rate update: %q, %v", body, err)
			}
			io.WriteString(w, record)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, route := range []string{"projects rate-limits", "admin projects rate-limits", "admin organization projects rate-limits", "admin:organization:projects:rate-limits"} {
		for _, name := range []string{"list", "list-rate-limits", "update", "update-rate-limit"} {
			t.Run(route+"/"+name, func(t *testing.T) {
				args := append(strings.Fields(route), name, "proj_example")
				if strings.HasPrefix(name, "update") {
					args = append(args, "rl_example", "--max-tokens-per-1-day", "0")
				}
				got := runSpendThresholdCommand(t, server, args...)
				require.Zero(t, got.code, got.stderr)
				require.Empty(t, got.stderr)
				require.Contains(t, got.stdout, "Max tokens per minute: 20")
				require.Contains(t, got.stdout, "Max tokens per day: 9007199254740993")
				require.Contains(t, got.stdout, "Max batch input tokens per day: 45")
				require.Contains(t, got.stdout, "Future: kept")
			})
		}
	}
	for _, format := range []string{"json", "jsonl", "yaml", "raw"} {
		got := runSpendThresholdCommand(t, server, "--format", format, "projects", "rate-limits", "list", "proj_example")
		require.Zero(t, got.code, got.stderr)
		require.Contains(t, got.stdout, "batch_1_day_max_input_tokens")
		require.Contains(t, got.stdout, "9007199254740993")
	}
	got := runSpendThresholdCommand(t, server, "projects", "rate-limits", "list", "proj_example", "--transform", "max_tokens_per_1_day")
	require.Zero(t, got.code, got.stderr)
	require.Equal(t, "9007199254740993", strings.TrimSpace(got.stdout))
}

func TestMainProjectRateLimitEmptyList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(r.URL.Path, "/denied/") {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":{"message":"synthetic denial"}}`)
			return
		}
		io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
	}))
	defer server.Close()
	for _, args := range [][]string{{"proj_empty"}, {"--project-id", "proj_empty"}} {
		got := runSpendThresholdCommand(t, server, append([]string{"projects", "rate-limits", "list"}, args...)...)
		require.Zero(t, got.code, got.stderr)
		require.Equal(t, "No rate limits returned for proj_empty.\n", got.stdout)
	}
	for _, args := range [][]string{{"--format", "jsonl"}, {"--max-items", "0"}, {"--transform", "model"}} {
		got := runSpendThresholdCommand(t, server, append([]string{"projects", "rate-limits", "list", "proj_empty"}, args...)...)
		require.Zero(t, got.code, got.stderr)
		require.NotContains(t, got.stdout, "No rate limits")
	}
	got := runSpendThresholdCommand(t, server, "projects", "rate-limits", "list", "denied", "--format-error", "json")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "synthetic denial")
}

func TestMainProjectRateLimitSources(t *testing.T) {
	const record = `{"id":"rl_example","object":"project.rate_limit","model":"demo","max_requests_per_1_minute":500,"max_tokens_per_1_minute":200000,"sources":{"max_tokens_per_1_minute":"organization_default","max_requests_per_1_minute":"project_override"}}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			io.WriteString(w, `{"object":"list","data":[`+record+`],"has_more":false}`)
		case http.MethodPost:
			io.WriteString(w, record)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	for _, action := range []string{"list", "update"} {
		t.Run(action, func(t *testing.T) {
			args := []string{"projects", "rate-limits", action, "proj_example"}
			if action == "update" {
				args = append(args, "rl_example", "--max-requests-per-1-minute", "500")
			}
			for _, format := range []string{"", "text", "json", "jsonl", "yaml", "raw"} {
				flags := []string{}
				if format != "" {
					flags = append(flags, "--format", format)
				}
				got := runSpendThresholdCommand(t, server, append(flags, args...)...)
				require.Zero(t, got.code, got.stderr)
				if format == "" || format == "text" {
					require.Equal(t, "Model: demo\nID: rl_example\nMax requests per minute: 500 (project override)\nMax tokens per minute: 200,000 (inherited from organization)\n", got.stdout)
					continue
				}
				require.Contains(t, got.stdout, "max_tokens_per_1_minute")
				require.Contains(t, got.stdout, "organization_default")
				require.Contains(t, got.stdout, "project_override")
				require.Contains(t, got.stdout, "200000")
				if format == "json" {
					want := record
					if action == "list" {
						want = "[" + record + "]"
					}
					require.JSONEq(t, want, got.stdout)
				}
			}
			got := runSpendThresholdCommand(t, server, append(args, "--transform", "sources.max_tokens_per_1_minute")...)
			require.Zero(t, got.code, got.stderr)
			require.JSONEq(t, `"organization_default"`, got.stdout)
		})
	}
}
