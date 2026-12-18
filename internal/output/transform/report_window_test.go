package transform

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestUsageReportBucketIdentity(t *testing.T) {
	const object = "organization.usage.completions.result"
	const record = `{"object":"organization.usage.completions.result","project_id":"proj_a","num_model_requests":1}`
	for _, tc := range []struct {
		name, times, results string
		repeat               bool
	}{
		{"timestamped", `"start_time":1,"end_time":2,`, record, true},
		{"missing start", `"end_time":2,`, record, false},
		{"missing end", `"start_time":1,`, record, false},
		{"no timestamps", "", record, false},
		{"empty", `"start_time":1,"end_time":2,`, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			acc := NewUsageAccumulator(object, "project_id", []UsageMetric{{Name: "num_model_requests"}}, 1, 2)
			page := func(more bool) []byte {
				return []byte(fmt.Sprintf(`{"data":[{%s"results":[%s]}],"has_more":%t,"next_page":"next"}`, tc.times, tc.results, more))
			}
			_, _, err := acc.AddPage(t.Context(), page(true))
			require.NoError(t, err)
			_, _, err = acc.AddPage(t.Context(), page(false))
			if tc.repeat {
				require.ErrorIs(t, err, ErrRepeatedReportBucket)
				return
			}
			require.NoError(t, err)
			rows, _, err := acc.Rows(t.Context())
			require.NoError(t, err)
			if tc.results == "" {
				require.Empty(t, rows)
			} else {
				require.Len(t, rows, 1)
				require.Equal(t, "2", *rows[0].Metrics["num_model_requests"])
			}
		})
	}
}
