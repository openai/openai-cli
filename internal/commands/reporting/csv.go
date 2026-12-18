package reporting

import (
	"strings"
	"unicode"
)

// CSVText protects text cells from spreadsheet interpretation. Apply it before
// terminal escaping and CSV quoting. Numbers and JSON keep their original values.
func CSVText(value string) string {
	trimmed := strings.TrimLeftFunc(value, unicode.IsSpace)
	if strings.ContainsAny(value, "\t\r\n") || trimmed != "" && strings.IndexByte("=+-@'", trimmed[0]) >= 0 {
		return "'" + value
	}
	return value
}
