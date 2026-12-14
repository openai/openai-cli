package costs

import (
	"strings"

	"github.com/openai/openai-cli/internal/commands/reporting"
	"github.com/openai/openai-cli/internal/output/transform"
)

// Report amounts are exact decimals. Round USD only after summing, without a
// float conversion. Retain compact scientific notation for extreme exponents.
func terminalAmount(amount, currency string) string {
	if amount == "" || strings.ContainsAny(amount, "eE") {
		return amount
	}
	sign := ""
	if strings.HasPrefix(amount, "-") {
		sign = "-"
		amount = amount[1:]
	}
	whole, fraction, _ := strings.Cut(amount, ".")
	if !strings.EqualFold(currency, "usd") {
		if fraction != "" {
			fraction = "." + fraction
		}
		return sign + reporting.Digits(whole) + fraction
	}
	if whole == "0" && len(fraction) > 2 && fraction[:2] == "00" {
		if sign == "-" {
			return "-$" + amount
		}
		return "<$0.01"
	}
	// One extra leading zero absorbs a carry across the dollar boundary.
	cents := []byte("0" + whole + (fraction + "00")[:2])
	if len(fraction) > 2 && fraction[2] >= '5' {
		for i := len(cents) - 1; i >= 0; i-- {
			if cents[i] != '9' {
				cents[i]++
				break
			}
			cents[i] = '0'
		}
	}
	point := len(cents) - 2
	return sign + "$" + reporting.Digits(strings.TrimPrefix(string(cents[:point]), "0")) + "." + string(cents[point:])
}

// terminalRows runs only after the machine output paths have been excluded.
func terminalRows(rows, totals []transform.CostRow, names map[string]string) []transform.CostRow {
	total := "Total"
	for i := range totals {
		totals[i].Label = &total
	}
	count := len(rows)
	rows = append(rows, totals...)
	for i := range rows {
		row := &rows[i]
		if i < count && row.Label != nil {
			label := *row.Label
			if name := names[label]; name != "" {
				label = name
			}
			row.Label = new(reporting.GroupLabel(label))
		}
		row.Amount = terminalAmount(row.Amount, row.Currency)
		row.ComparisonAmount = terminalAmount(row.ComparisonAmount, row.Currency)
		row.Change = terminalAmount(row.Change, row.Currency)
	}
	return rows
}
