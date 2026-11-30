package requestflag

import (
	"strconv"
	"strings"
)

// parseInteger treats unprefixed values as decimal, including leading zeros.
// Explicit binary, octal, and hexadecimal prefixes retain Go's base-0 syntax.
func parseInteger(value string) (int64, error) {
	digits := value
	if len(digits) > 0 && (digits[0] == '+' || digits[0] == '-') {
		digits = digits[1:]
	}
	if len(digits) >= 2 && digits[0] == '0' && strings.ContainsRune("bBoOxX", rune(digits[1])) {
		return strconv.ParseInt(value, 0, 64)
	}

	// Preserve digit separators without allowing leading, trailing, or doubled
	// underscores. ParseInt only accepts separators when using base 0.
	for i := 0; i < len(digits); i++ {
		if digits[i] == '_' && (i == 0 || i+1 == len(digits) ||
			digits[i-1] < '0' || digits[i-1] > '9' || digits[i+1] < '0' || digits[i+1] > '9') {
			return 0, &strconv.NumError{Func: "ParseInt", Num: value, Err: strconv.ErrSyntax}
		}
	}
	parsed, err := strconv.ParseInt(strings.ReplaceAll(value, "_", ""), 10, 64)
	if numErr, ok := err.(*strconv.NumError); ok {
		numErr.Num = value
	}
	return parsed, err
}
