//go:build !windows

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainOrgReportsTerminal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for Unix report PTY checks")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for Unix report PTY checks")
	}
	const costs = `{"object":"organization.costs.result","project_id":"proj_a","amount":{"currency":"usd","value":1234.994}},
		{"object":"organization.costs.result","project_id":"proj_b","amount":{"currency":"usd","value":0.004}},
		{"object":"organization.costs.result","project_id":"proj_c","amount":{"currency":"eur","value":17.05}}`
	const usage = `{"object":"organization.usage.completions.result","model":"Total","project_id":"proj_a","input_tokens":10000,"output_tokens":9,"num_model_requests":1234},
		{"object":"organization.usage.completions.result","model":"test-b","project_id":"proj_b","input_tokens":1,"output_tokens":null,"num_model_requests":3}`
	var lookups atomic.Int32
	var deny atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "Bearer "+setupAdminKey, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/organization/costs":
			_, _ = io.WriteString(w, costReportPage(costs, "", false))
		case "/organization/usage/completions":
			_, _ = io.WriteString(w, usageReportPage(usage, "", false))
		case "/organization/projects":
			lookups.Add(1)
			assert.Equal(t, "true", r.URL.Query().Get("include_archived"))
			if r.URL.Query().Get("after") == "" {
				_, _ = io.WriteString(w, `{"data":[{"id":"proj_a","name":"Research"}],"has_more":true,"last_id":"proj_a"}`)
				return
			}
			assert.Equal(t, "proj_a", r.URL.Query().Get("after"))
			if deny.Load() {
				w.WriteHeader(http.StatusForbidden)
				_, _ = io.WriteString(w, `{"error":{"message":"private message"}}`)
				return
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"proj_b","name":"Research","status":"archived"},{"id":"proj_c","name":"Research (proj_a)"}],"has_more":false}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	run := func(resource string, extra ...string) string {
		t.Helper()
		args := []string{"openai", "org", resource, "report", "--from", costReportFrom, "--to", costReportTo}
		if resource == "usage" {
			args = append(args, "--activity", "completions")
		}
		got := runFilesReceiptPTY(t, python, bash, t.TempDir(), server.URL, append(args, extra...), map[string]string{"OPENAI_ADMIN_KEY": setupAdminKey, "NO_COLOR": "1"})
		require.Zero(t, got.code, "%+v", got)
		require.Empty(t, got.stderr)
		return got.stdout
	}
	cost := run("costs")
	require.Contains(t, cost, "Period: Oct 1–7, 2026 UTC")
	require.Contains(t, cost, "Research (proj_a)")
	require.Contains(t, cost, "Research (proj_b)")
	require.Contains(t, cost, "Research (proj_a) (proj_c)")
	require.Contains(t, cost, "$1,234.99")
	require.Contains(t, cost, "<$0.01")
	require.Regexp(t, `Total +usd +\$1,235\.00`, cost)
	require.Regexp(t, `Total +eur +17\.05`, cost)
	require.EqualValues(t, 2, lookups.Load())

	byProject := run("usage")
	require.Contains(t, byProject, "Research (proj_a)")
	require.Regexp(t, `Total +10,001 +unknown +1,237`, byProject)
	require.EqualValues(t, 4, lookups.Load())
	byModel := run("usage", "--group-by", "model")
	require.Regexp(t, `"Total" +10,000 +9 +1,234`, byModel)
	require.Regexp(t, `Total +10,001 +unknown +1,237`, byModel)
	for _, resource := range []string{"costs", "usage"} {
		for _, flags := range [][]string{{"--format", "json"}, {"--export", "csv"}} {
			output := run(resource, flags...)
			require.Contains(t, output, "proj_a")
			require.NotContains(t, output, "Research")
			require.NotContains(t, output, "Total")
			if resource == "costs" {
				require.Contains(t, output, "1234.994")
			}
		}
	}
	require.EqualValues(t, 4, lookups.Load())
	deny.Store(true)
	fallback := run("costs")
	require.Contains(t, fallback, "proj_a")
	require.NotContains(t, fallback, "Research")
	require.NotContains(t, fallback, "private message")
	require.Contains(t, fallback, "$1,235.00")
	require.EqualValues(t, 6, lookups.Load())
}
