package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMainReportReplayedBucket(t *testing.T) {
	const cost = `{"object":"organization.costs.result","project_id":"proj_synthetic","amount":{"currency":"usd","value":10}}`
	const usage = `{"object":"organization.usage.completions.result","project_id":"proj_synthetic","num_model_requests":1,"input_tokens":20,"output_tokens":4}`
	for _, tc := range []struct {
		name, path, result string
		args               []string
	}{
		{"costs", summaryCostsPath, cost, []string{"costs", "report"}},
		{"usage", summaryUsagePath, usage, []string{"admin", "usage", "report", "--activity", "completions"}},
		{"summary costs", summaryCostsPath, cost, []string{"usage", "summary"}},
		{"summary usage", summaryUsagePath, usage, []string{"usage", "summary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
					return
				}
				pages.Add(1)
				switch r.URL.Query().Get("page") {
				case "":
					_, _ = io.WriteString(w, costReportPage(tc.result, "second", true))
				case "second":
					_, _ = io.WriteString(w, costReportPage("", "third", true))
				case "third":
					_, _ = io.WriteString(w, costReportPage(tc.result, "", false))
				default:
					t.Error("unexpected cursor")
					w.WriteHeader(http.StatusBadRequest)
				}
			})
			args := append([]string{"openai"}, tc.args...)
			args = append(args, "--from", costReportFrom, "--to", costReportTo, "--format", "json")
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), args...)
			require.EqualValues(t, 3, pages.Load())
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "repeated")
			require.NotContains(t, got.stderr, "proj_synthetic")
		})
	}
}

func TestMainCostReportDistinctBuckets(t *testing.T) {
	const result = `{"object":"organization.costs.result","project_id":"proj_a","amount":{"currency":"usd","value":10}}`
	server, requests := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			_, _ = io.WriteString(w, costReportPage(result, "second", true))
		case "second":
			// A different group can have exactly the same charge on the same day.
			_, _ = io.WriteString(w, costReportPage(strings.Replace(result, "proj_a", "proj_b", 1), "third", true))
		case "third":
			// Another day can contain exactly the same results.
			_, _ = fmt.Fprintf(w, `{"data":[{"object":"bucket","start_time":1790899200,"end_time":1790985600,"results":[%s]}],"has_more":false}`, result)
		default:
			t.Error("unexpected cursor")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), costReportArgs("--format", "json")...)
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 3, requests.Load())
	require.JSONEq(t, `[{"project_id":"proj_a","currency":"usd","amount":"20"},{"project_id":"proj_b","currency":"usd","amount":"10"}]`, gjson.Get(got.stdout, "rows").Raw)
}

func TestMainReportRejectsLossyIdentity(t *testing.T) {
	const cost = `{"object":"organization.costs.result","project_id":"proj_synthetic","amount":{"currency":"usd","value":10}}`
	const usage = `{"object":"organization.usage.completions.result","project_id":"proj_synthetic","num_model_requests":1,"input_tokens":20,"output_tokens":4}`
	for _, tc := range []struct {
		name, path, page string
		args             []string
	}{
		{"costs cursor", summaryCostsPath, strings.Replace(costReportPage(cost, "private", true), "private", `private\ud800`, 1), []string{"costs", "report"}},
		{"usage cursor", summaryUsagePath, strings.Replace(costReportPage(usage, "private", true), "private", "private\xff", 1), []string{"admin", "usage", "report", "--activity", "completions"}},
		{"summary currency", summaryCostsPath, costReportPage(strings.Replace(cost, "usd", "private\xff", 1), "", false), []string{"usage", "summary"}},
		{"summary group", summaryUsagePath, costReportPage(strings.Replace(usage, "proj_synthetic", `private\udfff`, 1), "", false), []string{"usage", "summary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var pages atomic.Int32
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == tc.path && pages.Add(1) == 1 {
					_, _ = io.WriteString(w, tc.page)
					return
				}
				_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
			})
			args := append([]string{"openai"}, tc.args...)
			args = append(args, "--from", costReportFrom, "--to", costReportTo, "--format", "json")
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), args...)
			require.EqualValues(t, 1, pages.Load())
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotContains(t, got.stderr, "private")
		})
	}
}
