package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

	"github.com/stretchr/testify/require"
)

func usageReportArgs(extra ...string) []string {
	return append([]string{"openai", "admin", "usage", "report"}, extra...)
}

func usageReportEnv(server *httptest.Server) []string {
	return []string{
		"OPENAI_BASE_URL=" + server.URL,
		"OPENAI_ADMIN_KEY=synthetic-usage-report-admin",
		"OPENAI_API_KEY=synthetic-usage-report-project",
		"FORCE_COLOR=0",
		"GOMAXPROCS=2",
	}
}

func usageReportFixture(t *testing.T, path, grouping string, handler http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	count := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/organization/usage/"+path {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if r.Header.Get("Authorization") != "Bearer synthetic-usage-report-admin" {
			t.Error("usage report did not select the Admin API key")
		}
		if values := r.URL.Query()["group_by[]"]; len(values) != 1 || values[0] != grouping {
			t.Errorf("group_by[] = %q; want %q", values, grouping)
		}
		if width := r.URL.Query().Get("bucket_width"); width != "1d" {
			t.Errorf("bucket_width = %q; want 1d", width)
		}
		w.Header().Set("Content-Type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return server, count
}

func usageReportPage(results, cursor string, more bool) string {
	return fmt.Sprintf(`{"data":[{"results":[%s]}],"has_more":%t,"next_page":%q}`, results, more, cursor)
}

func TestMainUsageReportRejectsBucketOutsideRequestedDates(t *testing.T) {
	server, _ := usageReportFixture(t, "embeddings", "project_id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"data":[{"start_time":86400,"end_time":172800,"results":[]}],"has_more":false}`)
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", "embeddings", "--from", costReportFrom, "--to", costReportTo)...)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid report data")
}

func TestMainUsageReportExactAndPartialJSON(t *testing.T) {
	completion := func(project, measures string) string {
		return `{"object":"organization.usage.completions.result","project_id":` + project + "," + measures + "}"
	}
	first := completion(`"proj_b"`, `"input_tokens":9223372036854775807,"output_tokens":4,"num_model_requests":1`) + "," +
		completion(`null`, `"input_tokens":0,"output_tokens":0,"num_model_requests":0`)
	last := completion(`"proj_b"`, `"input_tokens":1,"output_tokens":null,"num_model_requests":1,"future":1e10000`)
	server, count := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("start_time") != "1790812800" || query.Get("end_time") != "1791417600" {
			t.Errorf("unexpected UTC range: %s", r.URL.RawQuery)
		}
		switch query.Get("page") {
		case "":
			_, _ = io.WriteString(w, usageReportPage(first, "two", true))
		case "two":
			_, _ = io.WriteString(w, usageReportPage("", "three", true))
		case "three":
			_, _ = io.WriteString(w, usageReportPage(last, "", false))
		default:
			t.Errorf("unexpected cursor: %q", query.Get("page"))
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", "completions", "--from", "2026-10-01", "--to", "2026-10-08", "--format", "json")...)
	require.Zero(t, got.code, "%+v", got)
	require.Empty(t, got.stderr)
	require.EqualValues(t, 3, count.Load())
	require.JSONEq(t, `{"from":"2026-10-01","to":"2026-10-08","timezone":"UTC","start_time":1790812800,"end_time":1791417600,"group_by":"project","partial":true,"activities":[{"activity":"completions","status":"partial","rows":[
		{"group_id":null,"metrics":{"input_tokens":"0","output_tokens":"0","num_model_requests":"0"}},
		{"group_id":"proj_b","metrics":{"input_tokens":"9223372036854775808","output_tokens":null,"num_model_requests":"2"}}
	]}]}`, got.stdout)
}

func TestMainUsageReportRelativeRangeAndCSV(t *testing.T) {
	before := time.Now().UTC().Truncate(24 * time.Hour).Unix()
	server, _ := usageReportFixture(t, "audio_transcriptions", "model", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		start, startErr := strconv.ParseInt(query.Get("start_time"), 10, 64)
		end, endErr := strconv.ParseInt(query.Get("end_time"), 10, 64)
		if startErr != nil || endErr != nil || end-start != 30*86400 || end%86400 != 0 ||
			end < before || end > time.Now().UTC().Truncate(24*time.Hour).Unix() {
			t.Errorf("incorrect relative UTC range: %s", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.audio_transcriptions.result","model":"=demo","seconds":17,"num_model_requests":1}`, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--since", "30d", "--activity", "audio-transcriptions", "--group-by", "model", "--export", "csv")...)
	require.Zero(t, got.code, "%+v", got)
	require.Empty(t, got.stderr)
	require.Equal(t, "activity,model,measure,value,status,reason\naudio-transcriptions,'=demo,seconds,17,complete,\naudio-transcriptions,'=demo,num_model_requests,1,complete,\n", got.stdout)
}

func TestMainUsageReportImagesByUser(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/organization/usage/images" {
			_, _ = io.WriteString(w, usageReportPage("", "", false))
			return
		}
		if groups := r.URL.Query()["group_by[]"]; len(groups) != 1 || groups[0] != "user_id" {
			t.Errorf("group_by[] = %q; want user_id", groups)
		}
		switch page := r.URL.Query().Get("page"); page {
		case "":
			_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.images.result","user_id":"user_a","images":3,"num_model_requests":2},
				{"object":"organization.usage.images.result","user_id":"user_b","images":4,"num_model_requests":1}`, "two", true))
		case "two":
			_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.images.result","user_id":"user_a","images":5,"num_model_requests":3}`, "", false))
		default:
			t.Errorf("unexpected images page: %q", page)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	for _, activity := range []string{"images", "all"} {
		t.Run(activity, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", activity, "--group-by", "user", "--export", "csv")...)
			require.Zero(t, got.code, "%+v", got)
			require.Empty(t, got.stderr)
			require.Contains(t, got.stdout, "images,user_a,images,8,complete,\nimages,user_a,num_model_requests,5,complete,\n"+
				"images,user_b,images,4,complete,\nimages,user_b,num_model_requests,1,complete,\n")
		})
	}
}

func TestMainUsageReportStoragePeakAndInvalidRequests(t *testing.T) {
	server, count := usageReportFixture(t, "vector_stores", "project_id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.vector_stores.result","project_id":"proj_demo","usage_bytes":9},{"object":"organization.usage.vector_stores.result","project_id":"proj_demo","usage_bytes":11}`, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", "vector-stores")...)
	require.Zero(t, got.code, "%+v", got)
	require.Contains(t, got.stdout, "MAX DAILY USAGE BYTES")
	require.Contains(t, got.stdout, "proj_demo")
	require.Contains(t, got.stdout, "11")
	require.EqualValues(t, 1, count.Load())
	for _, invalid := range [][]string{
		{"--activity", "vector-stores", "--group-by", "model"},
		{"--since", "30d", "--from", "2026-10-01", "--to", "2026-10-08"},
		{"--since", "", "--from", "2026-10-01", "--to", "2026-10-08"},
		{"--from", "", "--since", "30d"},
		{"--export", "csv", "--format", "text"},
	} {
		got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs(invalid...)...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
	}
	require.EqualValues(t, 1, count.Load())
}

func TestMainUsageReportIncompletePaginationWritesNothing(t *testing.T) {
	server, count := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, usageReportPage("", "repeated", true))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", "completions", "--format", "json")...)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, strings.ToLower(got.stderr), "pagination stalled")
	require.EqualValues(t, 2, count.Load())
}

func TestMainUsageReportAliasesAndCredentialFreeHelp(t *testing.T) {
	withoutKeys := []string{"OPENAI_ADMIN_KEY=", "OPENAI_API_KEY=", "FORCE_COLOR=0"}
	for _, path := range [][]string{
		{"admin", "usage", "report"},
		{"admin", "organization", "usage", "report"},
		{"admin:organization:usage", "report"},
	} {
		args := append([]string{"openai"}, path...)
		help := runMainDispatchWithEnv(t, "bash", withoutKeys, append(args, "--help")...)
		require.Zero(t, help.code, "%+v", help)
		require.Contains(t, help.stdout, "Report organization API usage")
		server, count := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, usageReportPage("", "", false))
		})
		got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), append(args, "--activity", "completions")...)
		require.Zero(t, got.code, "%+v", got)
		require.Contains(t, got.stdout, "No usage records.")
		require.EqualValues(t, 1, count.Load())
	}
	help := runMainDispatchWithEnv(t, "bash", withoutKeys, "openai", "admin", "usage", "completions", "--help")
	require.Zero(t, help.code, "%+v", help)
	require.Contains(t, help.stdout, "--start-time")
}

func TestMainUsageReportRejectsAmbiguousCounts(t *testing.T) {
	server, count := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, usageReportPage(`{"object":"organization.usage.completions.result","project_id":"proj_demo","input_tokens":10,"INPUT_TOKENS":17}`, "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--activity", "completions", "--format", "json")...)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "invalid report data")
	require.EqualValues(t, 1, count.Load())
}

func TestMainUsageReportInterruptCancelsPaging(t *testing.T) {
	ready := make(chan struct{})
	canceled := make(chan struct{})
	server, requests := usageReportFixture(t, "completions", "project_id", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("page") == "" {
			_, _ = io.WriteString(w, usageReportPage("", "two", true))
			return
		}
		close(ready)
		<-r.Context().Done()
		close(canceled)
	})
	checkUsageInterrupt(t, server, ready, canceled, usageReportArgs("--activity", "completions", "--format", "json"))
	require.EqualValues(t, 2, requests.Load())
}

func checkUsageInterrupt(t *testing.T, server *httptest.Server, ready, canceled <-chan struct{}, command []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("os.Process.Signal cannot send os.Interrupt on Windows")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	binary, err := os.Executable()
	require.NoError(t, err)
	args := append([]string{"-test.run=^TestMainDispatchProcess$", "--"}, command...)
	child := exec.CommandContext(ctx, binary, args...)
	child.Env = append(usageReportEnv(server), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1")
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	require.NoError(t, child.Start())
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	waited := false
	defer func() {
		cancel()
		if !waited {
			<-done
		}
	}()
	select {
	case <-ready:
	case err := <-done:
		waited = true
		t.Fatalf("report exited before the second page: %v; stderr=%q", err, stderr.String())
	case <-ctx.Done():
		t.Fatal("report did not request the second page")
	}
	require.NoError(t, child.Process.Signal(os.Interrupt))
	err = <-done
	waited = true
	require.NoError(t, ctx.Err(), "report did not finish promptly after SIGINT")
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	require.Equal(t, 130, exit.ExitCode(), "stderr=%q", stderr.String())
	require.Empty(t, stdout.String())
	select {
	case <-canceled:
	case <-ctx.Done():
		t.Fatal("SIGINT did not cancel the pending HTTP request")
	}
}

func TestMainUsageReportCombinedActivityCoverage(t *testing.T) {
	calls := make(chan string, 22)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, ok := strings.CutPrefix(r.URL.Path, "/organization/usage/")
		if !ok || r.Method != http.MethodGet || r.URL.Query().Get("group_by[]") != "project_id" ||
			r.Header.Get("Authorization") != "Bearer synthetic-usage-report-admin" {
			t.Errorf("unexpected usage report request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		calls <- path
		w.Header().Set("Content-Type", "application/json")
		var results string
		switch path {
		case "completions":
			results = `{"object":"organization.usage.completions.result","project_id":"proj_demo","input_tokens":50,"output_tokens":12,"num_model_requests":1}`
		case "images":
			results = `{"object":"organization.usage.images.result","project_id":"proj_demo","images":3,"num_model_requests":2}`
		case "decisions":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"message":"private activity entitlement detail"}}`)
			return
		}
		_, _ = io.WriteString(w, usageReportPage(results, "", false))
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--since", "30d", "--group-by", "project", "--format", "json")...)
	require.Zero(t, got.code, "%+v", got)
	require.Empty(t, got.stderr)
	require.NotContains(t, got.stdout, "private activity entitlement detail")
	require.Len(t, calls, 11)
	var requested []string
	for len(calls) > 0 {
		requested = append(requested, <-calls)
	}
	require.ElementsMatch(t, []string{"audio_speeches", "audio_transcriptions", "code_interpreter_sessions", "completions", "decisions",
		"embeddings", "file_search_calls", "images", "moderations", "vector_stores", "web_search_calls"}, requested)
	var data struct {
		Partial    bool `json:"partial"`
		Activities []struct {
			Activity string `json:"activity"`
			Status   string `json:"status"`
			Reason   string `json:"reason"`
			Rows     []struct {
				Metrics map[string]*string `json:"metrics"`
			} `json:"rows"`
		} `json:"activities"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &data))
	require.True(t, data.Partial)
	require.Len(t, data.Activities, 11)
	for _, activity := range data.Activities {
		switch activity.Activity {
		case "completions":
			require.Equal(t, "complete", activity.Status)
			require.Len(t, activity.Rows, 1)
			require.NotNil(t, activity.Rows[0].Metrics["input_tokens"])
			require.Equal(t, "50", *activity.Rows[0].Metrics["input_tokens"])
		case "images":
			require.Equal(t, "complete", activity.Status)
			require.Len(t, activity.Rows, 1)
			require.NotNil(t, activity.Rows[0].Metrics["images"])
			require.Equal(t, "3", *activity.Rows[0].Metrics["images"])
		case "decisions":
			require.Equal(t, "unavailable", activity.Status)
			require.Equal(t, "access_denied", activity.Reason)
			require.Empty(t, activity.Rows)
		default:
			require.Equal(t, "no_records", activity.Status)
			require.Empty(t, activity.Rows)
		}
	}
	csv := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--export", "csv")...)
	require.Zero(t, csv.code, "%+v", csv)
	require.Contains(t, csv.stdout, "decisions,,,,unavailable,access_denied\n")
	require.Contains(t, csv.stdout, "images,proj_demo,images,3,complete,\n")
	require.Contains(t, csv.stdout, "audio-speeches,,,,no_records,\n")
}

func TestMainUsageReportAllUnavailableIsNonzero(t *testing.T) {
	requests := new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":{"message":"private activity entitlement detail"}}`)
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--group-by", "model", "--format", "json")...)
	require.NotZero(t, got.code)
	require.EqualValues(t, 8, requests.Load())
	require.True(t, json.Valid([]byte(got.stdout)), "%+v", got)
	require.Contains(t, got.stdout, `"reason":"grouping_not_supported"`)
	require.Contains(t, got.stdout, `"reason":"access_denied"`)
	require.Contains(t, got.stderr, "No usage activities were available")
	require.NotContains(t, got.stdout+got.stderr, "private activity entitlement detail")
}

func TestMainUsageReportFatalAuthenticationErrorHidesResponse(t *testing.T) {
	server, requests := usageReportFixture(t, "audio_speeches", "project_id", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"message":"private credential detail"}}`)
	})
	got := runMainDispatchWithEnv(t, "bash", usageReportEnv(server), usageReportArgs("--format", "json")...)
	require.NotZero(t, got.code)
	require.EqualValues(t, 1, requests.Load())
	require.Empty(t, got.stdout)
	require.True(t, json.Valid([]byte(got.stderr)), "%+v", got)
	require.Contains(t, got.stderr, "HTTP 401")
	require.Contains(t, got.stderr, "Authorization header")
	require.NotContains(t, got.stderr, "private credential detail")
}
