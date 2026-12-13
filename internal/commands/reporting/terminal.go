package reporting

import (
	"strconv"
	"strings"
	"time"
)

// DateRange displays both included days. The API end is exclusive.
func DateRange(start, end int64, zone string) string {
	first := time.Unix(start, 0).UTC()
	last := time.Unix(end, 0).UTC().AddDate(0, 0, -1)
	switch {
	case first.Equal(last):
		return first.Format("Jan 2, 2006") + " " + zone
	case first.Year() != last.Year():
		return first.Format("Jan 2, 2006") + "–" + last.Format("Jan 2, 2006") + " " + zone
	case first.Month() != last.Month():
		return first.Format("Jan 2") + "–" + last.Format("Jan 2, 2006") + " " + zone
	default:
		return first.Format("Jan 2") + "–" + last.Format("2, 2006") + " " + zone
	}
}

// Digits groups a nonnegative integer without limiting its precision.
func Digits(value string) string {
	if len(value) <= 3 {
		return value
	}
	var out strings.Builder
	out.Grow(len(value) + (len(value)-1)/3)
	first := (len(value)-1)%3 + 1
	out.WriteString(value[:first])
	for i := first; i < len(value); i += 3 {
		out.WriteByte(',')
		out.WriteString(value[i : i+3])
	}
	return out.String()
}

// GroupLabel distinguishes literal API labels from totals and missing IDs.
// Escape invisible controls and leading quotes so labels stay distinct.
func GroupLabel(value string) string {
	if strings.HasPrefix(value, `"`) || strings.EqualFold(value, "total") ||
		strings.TrimSpace(value) != value || strings.ContainsFunc(value, func(r rune) bool { return !strconv.IsPrint(r) }) ||
		value == "(unattributed)" || value == "(empty ID)" || value == "(empty project ID)" || value == "(empty line item)" {
		return strconv.Quote(value)
	}
	return value
}
