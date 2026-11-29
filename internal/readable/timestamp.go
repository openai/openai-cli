package readable

import (
	"os"
	"strings"
	"time"
)

// LocalTimestamp formats an absolute timestamp for human-readable CLI output.
// Include the offset so a local clock time remains unambiguous across DST.
func LocalTimestamp(timestamp time.Time) string {
	timestamp = localTimestampTime(timestamp)
	return timestamp.Format(timestampOffsetLayout(timestamp, localTimestampLayout()))
}

// LocalTimestampParts uses the same date and time in a grouped timeline.
func LocalTimestampParts(timestamp time.Time) (date, clock string) {
	timestamp = localTimestampTime(timestamp)
	dateLayout, timeLayout := localDateAndTimeLayouts()
	return timestamp.Format(dateLayout), timestamp.Format(timestampOffsetLayout(timestamp, timeLayout))
}

// LocalDate formats a calendar date without changing its day.
func LocalDate(date time.Time) string {
	dateLayout, _ := localDateAndTimeLayouts()
	return date.Format(dateLayout)
}

func localDateAndTimeLayouts() (string, string) {
	dateLayout, timeLayout, ok := strings.Cut(localTimestampLayout(), " ")
	if !ok {
		dateLayout, timeLayout = "2006-01-02", "15:04:05.999999999Z07:00"
	}
	return dateLayout, timeLayout
}

func localTimestampTime(timestamp time.Time) time.Time {
	local := timestamp.Local()
	if local.Year() < 0 || local.Year() > 9999 {
		return timestamp.UTC()
	}
	return local
}

func timestampOffsetLayout(timestamp time.Time, layout string) string {
	_, offset := timestamp.Zone()
	if offset%60 != 0 {
		// Historical zone offsets can include seconds.
		return strings.Replace(layout, "07:00", "07:00:00", 1)
	}
	return layout
}

func localTimestampLayout() string {
	for _, name := range []string{"LC_ALL", "LC_TIME", "LANG"} {
		if locale := os.Getenv(name); locale != "" {
			return timestampLayout(locale)
		}
	}
	return time.RFC3339Nano
}

func timestampLayout(locale string) string {
	locale, _, _ = strings.Cut(locale, ".")
	locale, _, _ = strings.Cut(locale, "@")
	locale = strings.ToLower(strings.ReplaceAll(locale, "-", "_"))
	switch locale {
	case "en_us", "en_ph":
		return "01/02/2006 03:04:05.999999999 PM -07:00"
	case "en_gb", "en_au", "en_nz", "en_ie", "en_in", "fr_fr", "es_es", "it_it":
		return "02/01/2006 15:04:05.999999999 -07:00"
	case "de_de", "de_at", "de_ch", "ru_ru":
		return "02.01.2006 15:04:05.999999999 -07:00"
	default:
		return time.RFC3339Nano
	}
}
