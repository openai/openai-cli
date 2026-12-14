package transform

import (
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
