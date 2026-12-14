package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const (
	summaryUsagePath = "/organization/usage/completions"
	summaryCostsPath = "/organization/costs"
)

func usageSummaryServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || (r.URL.Path != summaryUsagePath && r.URL.Path != summaryCostsPath) {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-usage-report-admin" {
			t.Error("summary did not use the Admin API key")
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestMainUsageSummaryProjectAndExactTotalsAcrossPages(t *testing.T) {
	const completion = `{"object":"organization.usage.completions.result","project_id":"proj_demo","num_model_requests":2,"output_tokens":3,"input_tokens":`
	const cost = `{"object":"organization.costs.result","project_id":"proj_demo","amount":`
	var calls atomic.Int32
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "org_demo", r.Header.Get("OpenAI-Organization"))
		assert.Equal(t, "proj_demo", r.Header.Get("OpenAI-Project"))
		q := r.URL.Query()
		assert.Equal(t, []string{"proj_demo"}, q["project_ids[]"])
		assert.Equal(t, []string{"project_id"}, q["group_by[]"])
		assert.Equal(t, costReportStart, q.Get("start_time"))
		assert.Equal(t, costReportEnd, q.Get("end_time"))
		assert.Equal(t, "1d", q.Get("bucket_width"))
		var page string
		switch r.URL.Path + "?" + q.Get("page") {
		case summaryUsagePath + "?":
			page = usageReportPage(completion+"9223372036854775807}", "usage/+=", true)
		case summaryUsagePath + "?usage/+=":
			page = usageReportPage("", "last", true)
		case summaryUsagePath + "?last":
			page = usageReportPage(completion+"1}", "", false)
		case summaryCostsPath + "?":
			page = costReportPage(cost+`{"value":0.100000000000000001,"currency":"usd"}}`, "cost/+= ", true)
		case summaryCostsPath + "?cost/+= ":
			page = costReportPage(cost+`{"value":0.2,"currency":"usd"}},`+cost+`{"value":-0.01,"currency":"eur"}}`, "", false)
		default:
			t.Error("unexpected pagination cursor")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, page)
	})
	env := append(usageReportEnv(server), "OPENAI_ORG_ID=org_env", "OPENAI_PROJECT_ID=proj_env")
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--organization", "org_demo", "--project", "proj_flag",
		"usage", "summary", "--header", "OpenAI-Project: proj_demo", "--from", costReportFrom, "--to", costReportTo, "--timezone", "UTC", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	require.Empty(t, got.stderr)
	require.EqualValues(t, 5, calls.Load())
	require.JSONEq(t, `{
		"from":"2026-10-01","to":"2026-10-08","timezone":"UTC","start_time":1790812800,"end_time":1791417600,
		"organization":"org_demo","project_id":"proj_demo","partial":false,
		"completions":{"status":"complete","requests":"4","input_tokens":"9223372036854775808","output_tokens":"6"},
		"costs":{"status":"complete","rows":[{"currency":"eur","amount":"-0.01"},{"currency":"usd","amount":"0.300000000000000001"}]}
	}`, got.stdout)
}

func TestMainUsageSummaryDefaultOrganizationRange(t *testing.T) {
	before := time.Now().UTC().Truncate(24 * time.Hour).Unix()
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.False(t, q.Has("project_ids[]"))
		assert.False(t, q.Has("group_by[]"))
		start, err := strconv.ParseInt(q.Get("start_time"), 10, 64)
		assert.NoError(t, err)
		end, err := strconv.ParseInt(q.Get("end_time"), 10, 64)
		assert.NoError(t, err)
		assert.EqualValues(t, 30*86400, end-start)
		assert.EqualValues(t, 0, end%86400)
		assert.GreaterOrEqual(t, end, before)
		assert.LessOrEqual(t, end, time.Now().UTC().Truncate(24*time.Hour).Unix())
		body := usageReportPage(`{"object":"organization.usage.completions.result","input_tokens":12,"output_tokens":3,"num_model_requests":2}`, "", false)
		if r.URL.Path == summaryCostsPath {
			body = usageReportPage(`{"object":"organization.costs.result","project_id":"proj_a","amount":{"value":0.1,"currency":"usd"}},
				{"object":"organization.costs.result","project_id":null,"amount":{"value":-0.09999,"currency":"usd"}}`, "", false)
		}
		_, _ = io.WriteString(w, body)
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary")
	require.Zero(t, got.code, "%+v", got)
	require.Empty(t, got.stderr)
	text := strings.Join(strings.Fields(got.stdout), " ")
	for _, want := range []string{"All projects", "end exclusive", "Completions", "Requests: 2", "Input tokens: 12", "Output tokens: 3", "Cost (all activity)", "0.00001", "All pages fetched."} {
		assert.Contains(t, text, want)
	}
}

func TestMainUsageSummaryMissingMeasureDoesNotBecomeZero(t *testing.T) {
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		records := ""
		if r.URL.Path == summaryUsagePath {
			records = `{"object":"organization.usage.completions.result","input_tokens":9,"output_tokens":3,"num_model_requests":1},
				{"object":"organization.usage.completions.result","input_tokens":2,"output_tokens":null,"num_model_requests":1}`
		}
		_, _ = io.WriteString(w, usageReportPage(records, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--format", "json")
	require.Zero(t, got.code, "%+v", got)
	require.True(t, gjson.Get(got.stdout, "partial").Bool())
	require.JSONEq(t, `{"status":"partial","requests":"2","input_tokens":"11","output_tokens":null}`, gjson.Get(got.stdout, "completions").Raw)
}

func TestMainUsageSummaryCurrencyCredentials(t *testing.T) {
	for _, tc := range []struct {
		name, currency string
		allowed        bool
	}{
		{"admin", "synthetic-usage-report-admin", false},
		{"embedded project key", "prefix-synthetic-usage-report-project-suffix", false},
		{"key pattern", "sk-admin-" + strings.Repeat("z", 36), false},
		{"short credential", "s", false},
		{"ordinary currency containing short credential", "usd", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == summaryUsagePath:
					_, _ = io.WriteString(w, usageReportPage("", "", false))
				case r.URL.Query().Get("page") == "":
					_, _ = io.WriteString(w, costReportPage(`{"object":"organization.costs.result","amount":{"currency":"eur","value":1}}`, "more", true))
				default:
					_, _ = io.WriteString(w, costReportPage(`{"object":"organization.costs.result","amount":{"currency":"`+tc.currency+`","value":2}}`, "", false))
				}
			})
			env := append(usageReportEnv(server), "OPENAI_WEBHOOK_SECRET=s")
			for _, format := range []string{"text", "json"} {
				t.Run(format, func(t *testing.T) {
					got := runMainDispatchWithEnv(t, "bash", env, "openai", "usage", "summary", "--from", costReportFrom, "--to", costReportTo, "--format", format, "--format-error", format)
					if tc.allowed {
						require.Zero(t, got.code, got.stderr)
						require.Contains(t, got.stdout, "usd")
						require.Contains(t, got.stdout, "eur")
						require.Empty(t, got.stderr)
						return
					}
					require.Equal(t, 1, got.code)
					require.Empty(t, got.stdout)
					require.Contains(t, got.stderr, "invalid currency")
					require.Contains(t, got.stderr, "OPENAI_BASE_URL")
					if len(tc.currency) > 1 {
						require.NotContains(t, got.stderr, tc.currency)
					}
					if format == "json" {
						require.True(t, gjson.Valid(got.stderr))
					}
				})
			}
		})
	}
}

func TestMainUsageSummaryMissingAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		denyUsage, denyCosts bool
	}{
		{"empty", false, false},
		{"usage denied", true, false},
		{"costs denied", false, true},
		{"both denied", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, []string{"proj_demo"}, r.URL.Query()["project_ids[]"])
				if (r.URL.Path == summaryUsagePath && tc.denyUsage) || (r.URL.Path == summaryCostsPath && tc.denyCosts) {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"error":{"message":"private entitlement detail"}}`)
					return
				}
				_, _ = io.WriteString(w, usageReportPage("", "", false))
			})
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--since", "7d", "--project-id", "proj_demo", "--format", "json")
			require.Equal(t, tc.denyUsage && tc.denyCosts, got.code != 0, "%+v", got)
			require.NotContains(t, got.stdout+got.stderr, "private entitlement detail")
			require.True(t, gjson.Valid(got.stdout), "%+v", got)
			data := gjson.Parse(got.stdout)
			require.Equal(t, tc.denyUsage || tc.denyCosts, data.Get("partial").Bool())
			if tc.denyUsage {
				require.JSONEq(t, `{"status":"unavailable","reason":"access_denied","requests":null,"input_tokens":null,"output_tokens":null}`, data.Get("completions").Raw)
			} else {
				require.JSONEq(t, `{"status":"no_records","requests":"0","input_tokens":"0","output_tokens":"0"}`, data.Get("completions").Raw)
			}
			if tc.denyCosts {
				require.JSONEq(t, `{"status":"unavailable","reason":"access_denied","rows":[]}`, data.Get("costs").Raw)
			} else {
				require.JSONEq(t, `{"status":"no_records","rows":[]}`, data.Get("costs").Raw)
			}
		})
	}
}

func TestMainUsageSummaryRejectsIncompleteOrUnrelatedResults(t *testing.T) {
	for _, tc := range []struct{ name, path, page string }{
		{"usage cursor missing", summaryUsagePath, usageReportPage("", "", true)},
		{"cost cursor repeated", summaryCostsPath, costReportPage("", "same", true)},
		{"other usage", summaryUsagePath, usageReportPage(`{"object":"organization.usage.completions.result","project_id":"proj_other","num_model_requests":1,"input_tokens":2,"output_tokens":3}`, "", false)},
		{"other costs", summaryCostsPath, costReportPage(`{"object":"organization.costs.result","project_id":"proj_other","amount":{"currency":"usd","value":1}}`, "", false)},
		{"invalid cost", summaryCostsPath, costReportPage(`{"object":"organization.costs.result","project_id":"proj_demo","amount":{"currency":"usd"}}`, "", false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.path {
					_, _ = io.WriteString(w, usageReportPage("", "", false))
					return
				}
				if calls.Add(1) > 2 {
					t.Error("requested a stalled page again")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				_, _ = io.WriteString(w, tc.page)
			})
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--from", costReportFrom, "--to", costReportTo, "--project", "proj_demo")
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotEmpty(t, got.stderr)
			require.NotContains(t, got.stderr, "proj_other")
			require.Positive(t, calls.Load())
		})
	}
}

func TestMainUsageSummaryValidatesBeforeRequests(t *testing.T) {
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid summary issued a request")
		w.WriteHeader(http.StatusBadRequest)
	})
	for _, flags := range [][]string{
		{"--from", costReportFrom},
		{"--from", costReportFrom, "--to", costReportTo, "--timezone", "America/Los_Angeles"},
		{"--since", "7d", "--from", costReportFrom, "--to", costReportTo},
		{"--since="}, {"--since", "last-month"}, {"--project-id="}, {"--project-id=synthetic-usage-report-admin"}, {"--project", "proj_a", "--project-id", "proj_b"},
		{"--format", "raw"}, {"--transform", "requests"}, {"--raw-output"}, {"extra"},
	} {
		args := append([]string{"openai", "usage", "summary"}, flags...)
		got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), args...)
		require.NotZero(t, got.code, "%v: %+v", flags, got)
		require.Empty(t, got.stdout, "%v", flags)
		require.NotContains(t, got.stderr, "--period", "%v", flags)
	}
}

func TestMainUsageSummaryProfile(t *testing.T) {
	var calls atomic.Int32
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "org_work", r.Header.Get("OpenAI-Organization"))
		assert.Equal(t, "proj_work", r.Header.Get("OpenAI-Project"))
		assert.Equal(t, []string{"proj_work"}, r.URL.Query()["project_ids[]"])
		_, _ = io.WriteString(w, usageReportPage("", "", false))
	})
	env := append(profileProcessEnvironment(t.TempDir()), usageReportEnv(server)...)
	for _, args := range [][]string{
		{"openai", "profile", "create", "work"},
		{"openai", "profile", "set", "work", "--organization=org_work", "--project=proj_work"},
	} {
		got := runMainDispatchWithEnv(t, "bash", env, args...)
		require.Zero(t, got.code, got.stderr)
	}
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--profile=work", "usage", "summary", "--from", costReportFrom, "--to", costReportTo, "--timezone", "UTC")
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 2, calls.Load())
	require.Contains(t, got.stdout, "Organization: org_work\nProject: proj_work\nPeriod: 2026-10-01 to 2026-10-08 (UTC, end exclusive)")
	require.Contains(t, got.stdout, "No cost records.")
	require.NotContains(t, got.stdout, "USD")
}

func TestMainUsageSummaryLateCostFailure(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusBadRequest} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == summaryUsagePath:
					_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.completions.result","num_model_requests":5,"input_tokens":2,"output_tokens":1}`, "", false))
				case r.URL.Query().Get("page") == "":
					_, _ = io.WriteString(w, costReportPage(`{"object":"organization.costs.result","amount":{"currency":"usd","value":123.45}}`, "next", true))
				default:
					w.WriteHeader(status)
					_, _ = io.WriteString(w, `{"error":{"message":"private detail"}}`)
				}
			})
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--from", costReportFrom, "--to", costReportTo)
			require.NotContains(t, got.stdout+got.stderr, "private detail")
			require.NotContains(t, got.stdout+got.stderr, "123.45")
			if status == http.StatusForbidden {
				require.Zero(t, got.code, got.stderr)
				require.Contains(t, strings.Join(strings.Fields(got.stdout), " "), "Requests: 5")
				require.Contains(t, got.stdout, "Unavailable (access denied)")
				require.NotContains(t, got.stdout, "All pages fetched")
				return
			}
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.Contains(t, got.stderr, "costs (HTTP "+strconv.Itoa(status)+")")
		})
	}
}

func TestMainUsageSummaryRejectsIncompleteHTTPPages(t *testing.T) {
	for _, path := range []string{summaryUsagePath, summaryCostsPath} {
		for _, status := range []int{http.StatusAccepted, http.StatusPartialContent} {
			t.Run(strings.TrimPrefix(path, "/organization/")+"/"+http.StatusText(status), func(t *testing.T) {
				server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != path {
						_, _ = io.WriteString(w, usageReportPage("", "", false))
						return
					}
					if r.URL.Query().Get("page") == "" {
						_, _ = io.WriteString(w, usageReportPage("", "next", true))
						return
					}
					// A valid final JSON page does not establish a complete response.
					w.WriteHeader(status)
					_, _ = io.WriteString(w, usageReportPage("", "", false))
				})
				got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--format", "json")
				require.Equal(t, 1, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "HTTP "+strconv.Itoa(status))
				require.Contains(t, got.stderr, "Retry the same command")
			})
		}
	}
}

func TestMainUsageSummaryRejectsFalseEmptyPages(t *testing.T) {
	for _, path := range []string{summaryUsagePath, summaryCostsPath} {
		for name, page := range map[string]string{
			"error":             `{"object":"page","error":{"message":"private denial"},"data":[],"has_more":false}`,
			"wrong page type":   `{"object":"other","data":[],"has_more":false}`,
			"wrong bucket type": `{"data":[{"object":"other","results":[]}],"has_more":false}`,
			"bucket error":      `{"data":[{"object":"bucket","error":{"message":"private denial"},"results":[]}],"has_more":false}`,
		} {
			t.Run(strings.TrimPrefix(path, "/organization/")+"/"+name, func(t *testing.T) {
				server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
					switch {
					case r.URL.Path != path:
						_, _ = io.WriteString(w, usageReportPage("", "", false))
					case r.URL.Query().Get("page") == "":
						_, _ = io.WriteString(w, usageReportPage("", "second", true))
					default:
						_, _ = io.WriteString(w, page)
					}
				})
				got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), "openai", "usage", "summary", "--format=json")
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "invalid report data")
				require.NotContains(t, got.stderr, "private denial")
			})
		}
	}
}

func TestMainUsageSummaryInterruptDuringCosts(t *testing.T) {
	ready, canceled := make(chan struct{}), make(chan struct{})
	server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == summaryUsagePath:
			_, _ = io.WriteString(w, usageReportPage("", "", false))
		case r.URL.Query().Get("page") == "":
			_, _ = io.WriteString(w, costReportPage("", "two", true))
		default:
			close(ready)
			<-r.Context().Done()
			close(canceled)
		}
	})
	checkUsageInterrupt(t, server, ready, canceled, []string{"openai", "usage", "summary", "--format", "json"})
}

func TestMainUsageSummaryOutputFailurePreservesSourceStatus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix read-only stdout and closed pipes")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	for _, tc := range []struct {
		name, denied, want string
	}{
		{"both", "both", "Usage and costs are unavailable"},
		{"usage", summaryUsagePath, "Usage is unavailable"},
		{"costs", summaryCostsPath, "Costs are unavailable"},
		{"missing measure", "", "Some completion counts are unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := usageSummaryServer(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.denied == "both" || tc.denied == r.URL.Path {
					w.WriteHeader(http.StatusForbidden)
					_, _ = io.WriteString(w, `{"error":{"message":"private detail"}}`)
					return
				}
				records := ""
				if r.URL.Path == summaryUsagePath && tc.denied == "" {
					records = `{"object":"organization.usage.completions.result","input_tokens":9}`
				}
				_, _ = io.WriteString(w, usageReportPage(records, "", false))
			})
			for _, format := range []string{"text", "json"} {
				t.Run(format, func(t *testing.T) {
					reader, writer, err := os.Pipe()
					require.NoError(t, err)
					dest, other := reader, writer
					if format == "text" {
						dest, other = writer, reader
					}
					defer dest.Close()
					require.NoError(t, other.Close())
					ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
					defer cancel()
					child := exec.CommandContext(ctx, binary, "-test.run=^TestMainDispatchProcess$", "--",
						"openai", "usage", "summary", "--format", format, "--format-error", format)
					child.Env = append(usageReportEnv(server), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
					var stderr bytes.Buffer
					child.Stdout, child.Stderr = dest, &stderr
					err = child.Run()
					require.NoError(t, ctx.Err())
					var exit *exec.ExitError
					require.ErrorAs(t, err, &exit)
					require.Equal(t, 1, exit.ExitCode())
					if format == "json" {
						require.True(t, gjson.Valid(stderr.String()))
					}
					require.Contains(t, stderr.String(), tc.want)
					require.Contains(t, stderr.String(), "Could not write the usage summary")
					require.NotContains(t, stderr.String(), "private detail")
				})
			}
		})
	}
}
