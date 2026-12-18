package transform

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUsageTotals(t *testing.T) {
	rows := []UsageRow{
		{Metrics: map[string]*string{"input": new("18446744073709551615"), "output": nil}},
		{Metrics: map[string]*string{"input": new("1"), "output": new("42")}},
	}
	metrics := []UsageMetric{{Name: "input"}, {Name: "output"}}
	totals, err := UsageTotals(t.Context(), rows, metrics)
	require.NoError(t, err)
	require.Equal(t, "18446744073709551616", *totals["input"])
	require.Contains(t, totals, "output")
	require.Nil(t, totals["output"])
	peaks, err := UsageTotals(t.Context(), rows, []UsageMetric{{Name: "input", Maximum: true}})
	require.NoError(t, err)
	require.Nil(t, peaks)
}

func BenchmarkUsageAddPage(b *testing.B) {
	const result = `{"object":"usage","project_id":"proj","count":9007199254740993}`
	for _, tc := range []struct {
		name, extra, results string
	}{
		{"padded bucket", strings.Repeat("z", 2<<20), ""},
		{"many records", "", strings.Repeat(result+",", 999) + result},
	} {
		b.Run(tc.name, func(b *testing.B) {
			raw := []byte(`{"data":[{"object":"bucket","start_time":1,"end_time":2,"results":[` + tc.results + `],"extra":"` + tc.extra + `"}],"has_more":false,"next_page":null}`)
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				a := NewUsageAccumulator("usage", "project_id", []UsageMetric{{Name: "count"}}, 1, 2)
				if _, _, err := a.AddPage(b.Context(), raw); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestUsageStreamingPage(t *testing.T) {
	newAccumulator := func() *UsageAccumulator {
		return NewUsageAccumulator("usage", "project_id", []UsageMetric{{Name: "count"}}, 1, 2)
	}
	const record = `{"object":"usage","pr\u006fject_id":"p\"{}","count":9223372036854775807}`
	const page = `
	{"ignore":{"x":"}]\"{"}, "DATA": [{"start_time":1, "end_time":2, "re\u0073ults" : [ ` + record + `, ` + record + ` ] }],
	"ignore":1e10000,"has_more":true,"next_page":"n\u0065xt"}
	`
	acc := newAccumulator()
	raw := []byte(page)
	more, next, err := acc.AddPage(t.Context(), raw)
	require.NoError(t, err)
	clear(raw)
	require.True(t, more)
	require.Equal(t, "next", next)
	rows, partial, err := acc.Rows(t.Context())
	require.NoError(t, err)
	require.False(t, partial)
	require.Len(t, rows, 1)
	require.Equal(t, `p"{}`, *rows[0].GroupID)
	require.Equal(t, "18446744073709551614", *rows[0].Metrics["count"])

	for name, invalid := range map[string]string{
		"trailing document":  page + "{}",
		"bad ignored field":  strings.Replace(page, "1e10000", "[1,]", 1),
		"duplicate data":     strings.Replace(page, `"DATA"`, `"d\u0061ta":[],"DATA"`, 1),
		"duplicate results":  strings.Replace(page, `"re\u0073ults"`, `"Results":[],"re\u0073ults"`, 1),
		"duplicate metric":   strings.Replace(page, `"count"`, `"CO\u0055NT":1,"count"`, 1),
		"fractional counter": strings.Replace(page, "9223372036854775807", "1.0", 1),
		"overflow":           strings.Replace(page, "9223372036854775807", "9223372036854775808", 1),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, err := newAccumulator().AddPage(t.Context(), []byte(invalid))
			require.Error(t, err)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = newAccumulator().AddPage(ctx, []byte(page))
	require.ErrorIs(t, err, context.Canceled)
}

func TestUsageCancelWhileSkippingLargeField(t *testing.T) {
	// The page has only a few tokens. Cancellation must be checked inside
	// the ignored string, before the reader reaches the malformed suffix.
	raw := []byte(`{"data":[{"results":[],"extra":"` + strings.Repeat("x", 2<<20) + `"}],"has_more":false!}`)
	ctx := costTestCancelAfter(t, 20)
	a := NewUsageAccumulator("usage", "project_id", []UsageMetric{{Name: "count"}}, 1, 2)
	_, _, err := a.AddPage(ctx, raw)
	require.ErrorIs(t, err, context.Canceled)
}

func TestUsageRejectsLateErrorsBeforeExposingTotals(t *testing.T) {
	const bucket = `{"start_time":1,"end_time":2,"results":[{"object":"usage","count":1}]}`
	for name, raw := range map[string]string{
		"late envelope error":      `{"data":[` + bucket + `],"has_more":false,"error":{}}`,
		"late bucket error":        `{"data":[` + strings.TrimSuffix(bucket, "}") + `,"error":{}}],"has_more":false}`,
		"repeated after separator": `{"data":[` + bucket + `,   ` + bucket + `],"has_more":false}`,
	} {
		t.Run(name, func(t *testing.T) {
			a := NewUsageAccumulator("usage", "", []UsageMetric{{Name: "count"}}, 1, 2)
			_, _, err := a.AddPage(t.Context(), []byte(raw))
			require.Error(t, err)
			if name == "repeated after separator" {
				require.ErrorIs(t, err, ErrRepeatedReportBucket)
			}
			rows, _, rowErr := a.Rows(t.Context())
			require.ErrorIs(t, rowErr, err)
			require.Empty(t, rows)
			_, _, nextErr := a.AddPage(t.Context(), []byte(`{"data":[],"has_more":false}`))
			require.ErrorIs(t, nextErr, err)
		})
	}
}
