package requestflag

import (
	"encoding/json"
	"errors"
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

// jsonInteger converts a valid JSON number to int64 without rounding or expanding
// an unbounded exponent. Only exactly integral, in-range values are accepted.
func jsonInteger(number json.Number) (int64, error) {
	invalid := errors.New("expected an exact integer in int64 range")
	raw := string(number)
	negative := strings.HasPrefix(raw, "-")
	raw = strings.TrimPrefix(raw, "-")
	mantissa, exponent := raw, "0"
	if i := strings.IndexAny(raw, "eE"); i >= 0 {
		mantissa, exponent = raw[:i], raw[i+1:]
	}
	fraction := 0
	if i := strings.IndexByte(mantissa, '.'); i >= 0 {
		fraction = len(mantissa) - i - 1
		mantissa = mantissa[:i] + mantissa[i+1:]
	}
	digits := strings.TrimLeft(mantissa, "0")
	if digits == "" {
		return 0, nil
	}
	trimmed := strings.TrimRight(digits, "0")
	fraction -= len(digits) - len(trimmed)
	digits = trimmed
	exp, err := strconv.Atoi(exponent)
	// A nonzero value with an exponent beyond the input length cannot be an
	// in-range integer. Check before subtraction, and never allocate its zeros.
	if err != nil || exp < -len(raw) || exp > len(raw)+19 {
		return 0, invalid
	}
	power := exp - fraction
	if power < 0 || power > 19 || len(digits) > 19-power {
		return 0, invalid
	}
	digits += strings.Repeat("0", power)
	if negative {
		digits = "-" + digits
	}
	value, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, invalid
	}
	return value, nil
}
