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
