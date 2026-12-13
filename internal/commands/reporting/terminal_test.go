package reporting

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestTerminalDateRange(t *testing.T) {
	date := func(s string) int64 {
		d, err := time.Parse(time.DateOnly, s)
		require.NoError(t, err)
		return d.Unix()
	}
	for _, test := range []struct{ from, to, want string }{
		{"2026-11-01", "2026-12-01", "Nov 1–30, 2026 UTC"},
		{"2024-02-29", "2024-03-01", "Feb 29, 2024 UTC"},
		{"2025-12-30", "2026-01-02", "Dec 30, 2025–Jan 1, 2026 UTC"},
		{"2026-06-23", "2026-07-04", "Jun 23–Jul 3, 2026 UTC"},
	} {
		require.Equal(t, test.want, DateRange(date(test.from), date(test.to), "UTC"))
	}
}

func TestTerminalLiteralLabels(t *testing.T) {
	for _, label := range []string{"Total", "total", "(unattributed)", "(empty ID)", "(empty project ID)", "(empty line item)"} {
		require.Equal(t, `"`+label+`"`, GroupLabel(label))
		require.NotEqual(t, GroupLabel(label), GroupLabel(`"`+label+`"`))
	}
	require.Equal(t, "Research", GroupLabel("Research"))
	require.Equal(t, `"Sales\u200b"`, GroupLabel("Sales\u200b"))
	require.Equal(t, `"Total\u200b"`, GroupLabel("Total\u200b"))
	require.Equal(t, `"Total "`, GroupLabel("Total "))
	require.Equal(t, "東京", GroupLabel("東京"))
}
