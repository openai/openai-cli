// Package reporting handles date windows shared by usage and cost reports.
package reporting

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// ResolveDates returns an explicit date pair or the last N complete UTC days.
// Callers validate endpoint-specific absolute dates and time zones.
func ResolveDates(from, to, since string, now time.Time) (string, string, error) {
	if since == "" {
		if from == "" || to == "" {
			return "", "", errors.New("supply both --from and --to, or use --since with a day count such as 30d")
		}
		return from, to, nil
	}
	if from != "" || to != "" {
		return "", "", errors.New("choose either --since or the --from and --to date range")
	}
	number, ok := strings.CutSuffix(since, "d")
	days, err := strconv.ParseUint(number, 10, 63)
	if !ok || err != nil || days == 0 {
		return "", "", errors.New("--since requires a positive number of complete UTC days, such as 30d")
	}
	end := now.UTC().Truncate(24 * time.Hour)
	if end.Unix() <= 0 || days >= uint64(end.Unix()/86400) {
		return "", "", errors.New("--since must start after the Unix epoch")
	}
	start := end.AddDate(0, 0, -int(days))
	return start.Format(time.DateOnly), end.Format(time.DateOnly), nil
}
