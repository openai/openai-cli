package main

import (
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestMainCostReportComparePeriods(t *testing.T) {
	const priorStart = "1790208000"
	server, seen := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		assert.Equal(t, []string{"line_item"}, q["group_by[]"])
		assert.Equal(t, []string{"proj_test"}, q["project_ids[]"])
		start := q.Get("start_time")
		current := start == costReportStart
		if current {
			assert.Equal(t, costReportEnd, q.Get("end_time"))
		} else {
			assert.Equal(t, priorStart, start)
			assert.Equal(t, costReportStart, q.Get("end_time"))
		}
		entry := func(label, currency, value string) string {
			return fmt.Sprintf(`{"object":"organization.costs.result","line_item":%s,"amount":{"currency":%q,"value":%s}}`, label, currency, value)
		}
		entries := []string{entry(`"compute"`, "usd", "9007199254740993.3")}
		more := q.Get("page") == ""
		if current && !more {
			entries = []string{entry("null", "usd", "0.2"), entry(`"compute"`, "eur", "-0.5")}
		}
		if !current && more {
			entries = []string{entry(`"compute"`, "usd", "9007199254740993.1")}
		}
		if !current && !more {
			entries = []string{entry(`""`, "usd", "-0.1")}
		}
		rawStart, err := strconv.ParseInt(start, 10, 64)
		assert.NoError(t, err)
		page := fmt.Sprintf(`{"object":"page","data":[{"object":"bucket","start_time":%d,"end_time":%d,"results":[%s]}],"has_more":%t,"next_page":"more"}`, rawStart, rawStart+86400, strings.Join(entries, ","), more)
		_, _ = io.WriteString(w, page)
	})
	run := func(comparison string, flags ...string) string {
		t.Helper()
		args := []string{"openai", "org", "costs", "report", "--from", costReportFrom, "--to", costReportTo, "--compare", comparison, "--group-by", "line-item", "--project-id", "proj_test"}
		result := runMainDispatchWithEnv(t, "bash", costReportEnv(server), append(args, flags...)...)
		require.Zero(t, result.code, "%+v", result)
		return result.stdout
	}
	report := run("previous", "--format", "json")
	require.Equal(t, "2026-09-24", gjson.Get(report, "comparison_period.from").Str)
	require.Equal(t, costReportFrom, gjson.Get(report, "comparison_period.to").Str)
	require.JSONEq(t, `[
		{"line_item": null, "currency":"usd", "amount":"0.2","comparison_amount":"0","change":"0.2"},
		{"line_item":"","currency":"usd","amount":"0","comparison_amount":"-0.1","change":"0.1"},
		{"line_item":"compute","currency":"eur","amount":"-0.5","comparison_amount":"0","change":"-0.5"},
		{"line_item":"compute","currency":"usd","amount":"9007199254740993.3","comparison_amount":"9007199254740993.1","change":"0.2"}]`, gjson.Get(report, "rows").Raw)
	rows, err := csv.NewReader(strings.NewReader(run("2026-09-24..2026-10-01", "--export", "csv"))).ReadAll()
	require.NoError(t, err)
	require.Equal(t, []string{"line_item", "currency", "amount", "comparison_amount", "change"}, rows[0])
	require.Equal(t, []string{"compute", "usd", "9007199254740993.3", "9007199254740993.1", "0.2"}, rows[4])
	table := run("previous")
	require.Contains(t, table, "Comparison: 2026-09-24 to 2026-10-01")
	require.Contains(t, table, "CHANGE")
	require.EqualValues(t, 12, seen.Load())
}

func TestMainCostReportComparisonBoundsPaddingAndEscapesLabels(t *testing.T) {
	const mark = "\u200e"
	label := strings.Repeat("storage", 12) + mark
	currency := strings.Repeat("credit", 12) + mark
	largeAmount := strings.Repeat("9", 72)
	server, _ := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		start, err := strconv.ParseInt(r.URL.Query().Get("start_time"), 10, 64)
		assert.NoError(t, err)
		_, _ = fmt.Fprintf(w, `{"data":[{"start_time":%d,"end_time":%d,"results":[
			{"object":"organization.costs.result","line_item":"requests","amount":{"currency":"usd","value":2}},
			{"object":"organization.costs.result","line_item":%q,"amount":{"currency":%q,"value":%s}}
		]}],"has_more":false}`, start, start+86400, label, currency, largeAmount)
	})
	run := func(flags ...string) string {
		t.Helper()
		args := costReportArgs("--compare", "previous", "--group-by", "line-item")
		result := runMainDispatchWithEnv(t, "bash", costReportEnv(server), append(args, flags...)...)
		require.Zero(t, result.code, "%+v", result)
		return result.stdout
	}

	lines := strings.Split(strings.TrimSuffix(run("--format", "text"), "\n"), "\n")
	require.Len(t, lines, 5)
	require.Equal(t, []string{"requests", "usd", "2", "2", "0"}, strings.Fields(lines[3]))
	// Every aligned column occupies at most 32 cells plus two separator spaces.
	require.Len(t, lines[3], 4*(32+2)+len("0"))
	require.Equal(t, strings.TrimSuffix(label, mark)+`\u200e  `+
		strings.TrimSuffix(currency, mark)+`\u200e  `+largeAmount+"  "+largeAmount+"  0", lines[4])

	jsonReport := run("--format", "json")
	require.Equal(t, label, gjson.Get(jsonReport, "rows.1.line_item").Str)
	require.Equal(t, currency, gjson.Get(jsonReport, "rows.1.currency").Str)
	rows, err := csv.NewReader(strings.NewReader(run("--export", "csv"))).ReadAll()
	require.NoError(t, err)
	require.Equal(t, []string{label, currency, largeAmount, largeAmount, "0"}, rows[2])
}

func TestMainCostReportComparisonFailure(t *testing.T) {
	server, seen := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("start_time") == costReportStart {
			_, _ = io.WriteString(w, costReportPage("", "", false))
			return
		}
		http.Error(w, `{"error":{"message":"synthetic denied"}}`, http.StatusForbidden)
	})
	for _, value := range []string{"", "prior", "2026-10-08..2026-10-01", "2026-10-01..", "1969-12-01..2026-10-01"} {
		got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), costReportArgs("--compare", value)...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
	}
	require.Zero(t, seen.Load())
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), costReportArgs("--compare", "previous", "--format", "json")...)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.EqualValues(t, 2, seen.Load())
}

func TestMainCostReportExplicitComparisonUsesRequestedWindow(t *testing.T) {
	const julyFirst = "1782864000"
	const augustFirst = "1785542400"
	server, requests := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch q.Get("start_time") {
		case costReportStart:
			assert.Equal(t, costReportEnd, q.Get("end_time"))
		case julyFirst:
			assert.Equal(t, augustFirst, q.Get("end_time"))
		default:
			t.Errorf("unexpected start of comparison %s", q.Get("start_time"))
		}
		_, _ = io.WriteString(w, costReportPage("", "", false))
	})
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), costReportArgs("--compare", "2026-07-01..2026-08-01", "--format", "json")...)
	require.Zero(t, got.code, "%+v", got)
	require.JSONEq(t, "[]", gjson.Get(got.stdout, "rows").Raw)
	require.Equal(t, "2026-07-01", gjson.Get(got.stdout, "comparison_period.from").Str)
	require.EqualValues(t, 2, requests.Load())
}

func TestMainCostReportComparisonExactExpansion(t *testing.T) {
	server, _ := costReportServer(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		start, err := strconv.ParseInt(q.Get("start_time"), 10, 64)
		assert.NoError(t, err)
		value := "1"
		if q.Get("start_time") == costReportStart {
			value = "1e1048577"
		}
		_, _ = fmt.Fprintf(w, `{"data":[{"start_time":%d,"end_time":%d,"results":[{"object":"organization.costs.result","project_id":"proj_a","amount":{"currency":"usd","value":%s}}]}],"has_more":false}`, start, start+86400, value)
	})
	got := runMainDispatchWithEnv(t, "bash", costReportEnv(server), costReportArgs("--compare", "previous", "--format", "json")...)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "No report was written.")
	require.Contains(t, got.stderr, "--from 2026-09-24 --to 2026-10-01")
}
