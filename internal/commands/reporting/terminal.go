package reporting

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/jsonview"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/terminal"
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

// WriteJSON escapes display controls on terminals while preserving the JSON
// encoder's original output for files and pipelines.
func WriteJSON(out output.Writer, report any) error {
	if !terminal.IsWriterTerminal(out.Sink) {
		return json.NewEncoder(out).Encode(report)
	}
	var encoded strings.Builder
	if err := json.NewEncoder(&encoded).Encode(report); err != nil {
		return err
	}
	if err := out.Context.Err(); err != nil {
		return err
	}
	_, err := out.WriteString(jsonview.EscapeTerminalJSON(encoded.String()))
	return err
}
