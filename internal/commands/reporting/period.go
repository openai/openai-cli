// Package reporting handles date windows shared by usage and cost reports.
package reporting

import (
	"errors"
	"strconv"
	"strings"
	"time"
)

// ResolveDates returns an explicit date pair or a complete UTC reporting period.
// Callers validate endpoint-specific absolute dates and time zones.
func ResolveDates(from, to, since string, now time.Time) (string, string, error) {
	if since == "" {
		if from == "" || to == "" {
			return "", "", errors.New("supply both --from and --to, or use --since 30d or --since last-month")
		}
		return from, to, nil
	}
	if from != "" || to != "" {
		return "", "", errors.New("choose either --since or the --from and --to date range")
	}
	if since == "last-month" {
		year, month, _ := now.UTC().Date()
		end := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
		start := end.AddDate(0, -1, 0)
		if start.Unix() <= 0 {
			return "", "", errors.New("--since must start after the Unix epoch")
		}
		return start.Format(time.DateOnly), end.Format(time.DateOnly), nil
	}
	number, ok := strings.CutSuffix(since, "d")
	days, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil || days <= 0 || strings.HasPrefix(number, "+") {
		return "", "", errors.New("--since requires last-month or a positive number of complete UTC days, such as 30d")
	}
	end := now.UTC().Truncate(24 * time.Hour)
	const secondsPerDay = 24 * 60 * 60
	endDay := end.Unix() / secondsPerDay
	if days >= endDay {
		return "", "", errors.New("--since must start after the Unix epoch")
	}
	start := time.Unix((endDay-days)*secondsPerDay, 0).UTC()
	return start.Format(time.DateOnly), end.Format(time.DateOnly), nil
}
