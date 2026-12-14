// Package reporting shares date selection and terminal formatting across usage and costs.
package reporting

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
)

// ResolveDates uses the report default only when the caller omitted all range flags.
func ResolveDates(cmd *cli.Command, defaultSince string) (string, string, error) {
	if cmd.IsSet("period") && (cmd.IsSet("since") || cmd.IsSet("from") || cmd.IsSet("to")) {
		return "", "", errors.New("use --period last-month without --since, --from or --to")
	}
	for _, name := range []string{"from", "to", "since", "period"} {
		if cmd.IsSet(name) && cmd.String(name) == "" {
			return "", "", errors.New("--" + name + " requires a value")
		}
	}
	from, to, since, period := cmd.String("from"), cmd.String("to"), cmd.String("since"), cmd.String("period")
	if from == "" && to == "" && since == "" && period == "" {
		since = defaultSince
	}
	if since == "last-month" && cmd.Value("period") != nil {
		return "", "", errors.New("use --period last-month instead of --since last-month")
	}
	return resolveDates(from, to, since, period, time.Now())
}

func resolveDates(from, to, since, period string, now time.Time) (string, string, error) {
	if period != "" {
		if period != "last-month" {
			return "", "", errors.New("--period requires last-month")
		}
		year, month, _ := now.UTC().Date()
		end := time.Date(year, month, 1, 0, 0, 0, 0, time.UTC)
		start := end.AddDate(0, -1, 0)
		if start.Unix() <= 0 {
			return "", "", errors.New("--period must start after the Unix epoch")
		}
		return start.Format(time.DateOnly), end.Format(time.DateOnly), nil
	}
	if since == "" {
		if from == "" || to == "" {
			return "", "", errors.New("supply both --from and --to, or use --since 30d")
		}
		return from, to, nil
	}
	if from != "" || to != "" {
		return "", "", errors.New("choose either --since or the --from and --to date range")
	}
	number, ok := strings.CutSuffix(since, "d")
	days, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil || days <= 0 || strings.HasPrefix(number, "+") {
		return "", "", errors.New("use --since with a positive day count such as 30d")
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
