package reporting

import (
	"testing"
	"time"
)

func TestLastCompleteUTCDays(t *testing.T) {
	now := time.Date(2024, 3, 1, 20, 15, 0, 0, time.FixedZone("west", -8*3600))
	from, to, err := ResolveDates("", "", "30d", now)
	if err != nil || from != "2024-02-01" || to != "2024-03-02" {
		t.Fatalf("resolved %q to %q: %v", from, to, err)
	}
	for _, invalid := range []string{"0d", "-2d", "+1d", "1w", "1.5d", "9223372036854775807d", "9999999999999999999999999d", "2000000d"} {
		if _, _, err := ResolveDates("", "", invalid, now); err == nil {
			t.Errorf("accepted invalid period %q", invalid)
		}
	}
}

func TestLastCalendarMonthUTC(t *testing.T) {
	for _, tc := range []struct{ now, from, to string }{
		{"2024-03-31T23:00:00Z", "2024-02-01", "2024-03-01"},
		{"2025-03-01T00:00:00Z", "2025-02-01", "2025-03-01"},
		{"2026-12-31T16:00:00-08:00", "2026-12-01", "2027-01-01"},
		{"2026-06-01T01:00:00+02:00", "2026-04-01", "2026-05-01"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		if err != nil {
			t.Fatal(err)
		}
		from, to, err := ResolveDates("", "", "last-month", now)
		if err != nil || from != tc.from || to != tc.to {
			t.Errorf("at %s: got %q to %q, %v; want %s to %s", tc.now, from, to, err, tc.from, tc.to)
		}
	}
	if _, _, err := ResolveDates("2025-02-01", "2025-03-01", "last-month", time.Now()); err == nil {
		t.Error("accepted last-month with explicit dates")
	}
	if _, _, err := ResolveDates("", "", "last-month", time.Date(1970, 2, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Error("accepted a month starting at the Unix epoch")
	}
}
