package transform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/jsoncheck"
)

type CostGrouping string

const (
	// CostByCurrency combines all projects without mixing currencies.
	CostByCurrency CostGrouping = "currency"
	CostByProject  CostGrouping = "project"
	CostByLineItem CostGrouping = "line-item"
)

// APIField returns the wire name shared by the Costs request and report rows.
func (group CostGrouping) APIField() string {
	if group == CostByCurrency {
		return ""
	}
	if group == CostByLineItem {
		return "line_item"
	}
	return "project_id"
}

// CostRow contains an exact total for one group and currency.
// A nil label identifies unattributed costs in either grouping.
type CostRow struct {
	Label            *string
	Currency         string
	Amount           string
	ComparisonAmount string
	Change           string
	grouping         CostGrouping
}

func (row CostRow) MarshalJSON() ([]byte, error) {
	type amounts struct {
		Currency         string `json:"currency"`
		Amount           string `json:"amount"`
		ComparisonAmount string `json:"comparison_amount,omitempty"`
		Change           string `json:"change,omitempty"`
	}
	values := amounts{row.Currency, row.Amount, row.ComparisonAmount, row.Change}
	if row.grouping == CostByCurrency {
		return json.Marshal(values)
	}
	if row.grouping == CostByLineItem {
		return json.Marshal(struct {
			LineItem *string `json:"line_item"`
			amounts
		}{row.Label, values})
	}
	return json.Marshal(struct {
		ProjectID *string `json:"project_id"`
		amounts
	}{row.Label, values})
}

type costKey struct {
	label    string
	assigned bool
	currency string
}

// CostAccumulator sums raw Costs responses without floating-point conversion.
// Discard the accumulator after an error. Rows also preserves that failure.
type CostAccumulator struct {
	grouping CostGrouping
	window   reportWindow
	totals   map[costKey]costDecimal
	err      error
}

func NewCostAccumulator(grouping CostGrouping, start, end int64) *CostAccumulator {
	return &CostAccumulator{grouping: grouping, window: reportWindow{start: start, end: end}, totals: make(map[costKey]costDecimal)}
}

// AddPage validates a complete page and returns its pagination fields.
// The caller follows cursors and rejects missing or repeated continuation cursors.
func (a *CostAccumulator) AddPage(ctx context.Context, raw []byte) (more bool, next string, err error) {
	defer func() {
		if err != nil {
			a.err = err
		}
	}()
	if a.err != nil {
		return false, "", a.err
	}
	if err := jsoncheck.CheckUnicode(ctx, raw); err != nil {
		return false, "", err
	}
	var page struct {
		Object   json.RawMessage   `json:"object"`
		Error    json.RawMessage   `json:"error"`
		Data     []json.RawMessage `json:"data"`
		HasMore  *bool             `json:"has_more"`
		NextPage *string           `json:"next_page"`
	}
	if err = decodeCostObject(ctx, raw, &page, "object", "error", "data", "has_more", "next_page"); err != nil {
		return false, "", fmt.Errorf("invalid costs page: %w", err)
	}
	if err = validateReportEnvelope("page", page.Object, page.Error); err != nil {
		return false, "", err
	}
	if page.Data == nil || page.HasMore == nil {
		return false, "", errors.New("costs page requires data and has_more")
	}
	if a.totals == nil {
		a.totals = make(map[costKey]costDecimal)
	}
	for bucketIndex, rawBucket := range page.Data {
		var bucket struct {
			Object  json.RawMessage   `json:"object"`
			Error   json.RawMessage   `json:"error"`
			Start   json.RawMessage   `json:"start_time"`
			End     json.RawMessage   `json:"end_time"`
			Results []json.RawMessage `json:"results"`
		}
		if err = decodeCostObject(ctx, rawBucket, &bucket, "object", "error", "results", "start_time", "end_time"); err != nil {
			return false, "", fmt.Errorf("invalid costs bucket %d: %w", bucketIndex, err)
		}
		if err = validateReportEnvelope("bucket", bucket.Object, bucket.Error); err != nil {
			return false, "", err
		}
		if err = a.window.acceptBucket(rawBucket, bucket.Start, bucket.End, len(bucket.Results) > 0); err != nil {
			return false, "", fmt.Errorf("invalid costs bucket %d: %w", bucketIndex, err)
		}
		if bucket.Results == nil {
			return false, "", fmt.Errorf("costs bucket %d requires results", bucketIndex)
		}
		for resultIndex, rawResult := range bucket.Results {
			key, amount, resultErr := costResult(ctx, rawResult, a.grouping)
			if resultErr != nil {
				return false, "", fmt.Errorf("invalid cost in bucket %d, result %d: %w", bucketIndex, resultIndex, resultErr)
			}
			if previous, exists := a.totals[key]; exists {
				amount, err = previous.add(ctx, amount)
				if err != nil {
					return false, "", err
				}
			}
			a.totals[key] = amount
		}
	}
	if err = ctx.Err(); err != nil {
		return false, "", err
	}
	if page.NextPage != nil {
		next = *page.NextPage
	}
	return *page.HasMore, next, nil
}

func costResult(ctx context.Context, raw []byte, grouping CostGrouping) (costKey, costDecimal, error) {
	var result struct {
		Object    json.RawMessage `json:"object"`
		ProjectID json.RawMessage `json:"project_id"`
		LineItem  json.RawMessage `json:"line_item"`
		Amount    json.RawMessage `json:"amount"`
	}
	var key costKey
	fields := []string{"object", "amount"}
	if group := grouping.APIField(); group != "" {
		fields = append(fields, group)
	}
	if err := decodeCostObject(ctx, raw, &result, fields...); err != nil {
		return key, costDecimal{}, err
	}
	if len(result.Object) == 0 {
		return key, costDecimal{}, errors.New("cost result requires object")
	}
	if string(result.Object) != `"organization.costs.result"` {
		var object string
		if err := decodeCostJSON(ctx, result.Object, &object); err != nil {
			return key, costDecimal{}, err
		}
		if object != "organization.costs.result" {
			return key, costDecimal{}, errors.New("unsupported cost result object")
		}
	}
	if len(result.Amount) == 0 || bytes.Equal(result.Amount, []byte("null")) {
		return key, costDecimal{}, errors.New("cost requires an amount and a nonempty currency")
	}
	var money struct {
		Value    json.RawMessage `json:"value"`
		Currency string          `json:"currency"`
	}
	if err := decodeCostObject(ctx, result.Amount, &money, "value", "currency"); err != nil {
		return key, costDecimal{}, err
	}
	if strings.TrimSpace(money.Currency) == "" {
		return key, costDecimal{}, errors.New("cost requires an amount and a nonempty currency")
	}
	value := money.Value
	if len(value) == 0 || (value[0] != '-' && (value[0] < '0' || value[0] > '9')) {
		return key, costDecimal{}, errors.New("cost amount requires a numeric value")
	}
	amount, err := parseCostDecimal(ctx, string(value))
	if err != nil {
		return key, costDecimal{}, err
	}
	key.currency = money.Currency
	if grouping == CostByCurrency {
		return key, amount, nil
	}
	label := result.ProjectID
	if grouping == CostByLineItem {
		label = result.LineItem
	}
	if len(label) > 0 && !bytes.Equal(label, []byte("null")) {
		if err := decodeCostJSON(ctx, label, &key.label); err != nil {
			return key, costDecimal{}, err
		}
		key.assigned = true
	}
	return key, amount, nil
}

// Rows returns unattributed rows first, then sorts by label and currency.
// Empty reports contain no rows and do not infer a currency.
func (a *CostAccumulator) Rows(ctx context.Context) ([]CostRow, error) {
	return a.RowsComparedTo(ctx, nil)
}

// RowsComparedTo includes every group present in either period. A missing group
// contributes zero only after the caller has read both periods successfully.
func (a *CostAccumulator) RowsComparedTo(ctx context.Context, baseline *CostAccumulator) ([]CostRow, error) {
	if a.err != nil {
		return nil, a.err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if baseline != nil {
		if baseline.err != nil {
			return nil, baseline.err
		}
		if a.grouping != baseline.grouping {
			return nil, errors.New("cannot compare different cost groupings")
		}
	}
	rows := make([]CostRow, 0, len(a.totals))
	appendRow := func(key costKey) error {
		value := a.amount(key)
		amount, err := value.format(ctx)
		if err != nil {
			return err
		}
		row := CostRow{grouping: a.grouping, Currency: key.currency, Amount: amount}
		if key.assigned {
			row.Label = &key.label
		}
		if baseline != nil {
			previous := baseline.amount(key)
			row.ComparisonAmount, err = previous.format(ctx)
			if err != nil {
				return err
			}
			if previous.digits != "0" {
				previous.negative = !previous.negative
			}
			change, err := value.add(ctx, previous)
			if err != nil {
				return err
			}
			row.Change, err = change.format(ctx)
			if err != nil {
				return err
			}
		}
		rows = append(rows, row)
		return nil
	}
	for key := range a.totals {
		if err := appendRow(key); err != nil {
			return nil, err
		}
	}
	if baseline != nil {
		for key := range baseline.totals {
			if _, exists := a.totals[key]; !exists {
				if err := appendRow(key); err != nil {
					return nil, err
				}
			}
		}
	}
	if err := sortCostRows(ctx, rows); err != nil {
		return nil, err
	}
	return rows, nil
}

// CurrencyTotals sums the unrounded groups in report order. Keep each currency
// separate and use the same decimal precision rules as the individual rows.
func (a *CostAccumulator) CurrencyTotals(ctx context.Context, baseline *CostAccumulator, rows []CostRow) ([]CostRow, error) {
	sum := func(source *CostAccumulator) (*CostAccumulator, error) {
		if source == nil {
			return nil, nil
		}
		result := NewCostAccumulator(source.grouping, source.window.start, source.window.end)
		for _, row := range rows {
			key := costKey{currency: row.Currency}
			group := key
			if row.Label != nil {
				group.label, group.assigned = *row.Label, true
			}
			amount, err := result.amount(key).add(ctx, source.amount(group))
			if err != nil {
				return nil, err
			}
			result.totals[key] = amount
		}
		return result, nil
	}
	current, err := sum(a)
	if err != nil {
		return nil, err
	}
	previous, err := sum(baseline)
	if err != nil {
		return nil, err
	}
	return current.RowsComparedTo(ctx, previous)
}

func (a *CostAccumulator) amount(key costKey) costDecimal {
	if amount, ok := a.totals[key]; ok {
		return amount
	}
	return costDecimal{digits: "0"}
}

func sortCostRows(ctx context.Context, rows []CostRow) (err error) {
	// The standard sorter cannot return comparator errors. Recover only this call's
	// cancellation sentinel, following the imagefont cancellation wrapper pattern.
	stop := &struct{ err error }{}
	defer func() {
		if cause := recover(); cause != nil {
			if cause != stop {
				panic(cause)
			}
			err = stop.err
		}
	}()
	sort.Slice(rows, func(i, j int) bool {
		if err := ctx.Err(); err != nil {
			stop.err = err
			panic(stop)
		}
		left, right := rows[i], rows[j]
		if left.Label == nil || right.Label == nil {
			if (left.Label == nil) != (right.Label == nil) {
				return left.Label == nil
			}
		} else if *left.Label != *right.Label {
			return *left.Label < *right.Label
		}
		return left.Currency < right.Currency
	})
	return ctx.Err()
}

func decodeCostJSON(ctx context.Context, raw []byte, target any) error {
	reader := &costJSONReader{ctx: ctx, source: bytes.NewReader(raw)}
	decoder := json.NewDecoder(reader)
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("unexpected data after costs JSON")
	}
	return ctx.Err()
}

// Match encoding/json's case-insensitive field selection, including escaped keys.
// Unknown values remain raw JSON, so even enormous unknown numbers are ignored.
func decodeCostObject(ctx context.Context, raw []byte, target any, knownKeys ...string) error {
	decoder := json.NewDecoder(&costJSONReader{ctx: ctx, source: bytes.NewReader(raw)})
	decoder.UseNumber()
	opening, err := decoder.Token()
	if err != nil {
		return err
	}
	if opening != json.Delim('{') {
		return errors.New("costs data must be an object")
	}
	seen := make([]bool, len(knownKeys))
	for decoder.More() {
		if err := ctx.Err(); err != nil {
			return err
		}
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		key, ok := token.(string)
		if !ok {
			return errors.New("costs object requires string keys")
		}
		for i, known := range knownKeys {
			if strings.EqualFold(key, known) {
				if seen[i] {
					return fmt.Errorf("duplicate costs field %q", known)
				}
				seen[i] = true
				break
			}
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
	}
	if _, err := decoder.Token(); err != nil {
		return err
	}
	return decodeCostJSON(ctx, raw, target)
}

type costJSONReader struct {
	ctx    context.Context
	source *bytes.Reader
}

func (r *costJSONReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p[:min(len(p), 32*1024)])
}

// A decimal keeps a signed coefficient and a decimal scale, without float64.
// Arithmetic expands only digits required by the exact sum and polls cancellation.
// Raw coefficients are uncapped. Exponent expansion has a report-local bound.
type costDecimal struct {
	digits       string
	scale        int
	negative     bool
	sourceDigits int // Largest original API coefficient contributing to this total.
}

const costMaxInt = int(^uint(0) >> 1)

// Bound each total against its largest original API coefficient, across all pages.
// Expanded totals never increase this baseline. Raw coefficients remain uncapped.
const costMaxExpansion = 1 << 20

var errCostPrecision = errors.New("cost amount exceeds addressable decimal precision")

// ErrProjectCostExpansion identifies exact sums that exceed the report's expansion budget.
var ErrProjectCostExpansion = errors.New("exact cost addition requires more than 1048576 additional alignment digits")

func parseCostDecimal(ctx context.Context, raw string) (costDecimal, error) {
	value := costDecimal{negative: strings.HasPrefix(raw, "-")}
	if value.negative {
		raw = raw[1:]
	}
	var exponentText string
	if exponentIndex := strings.IndexAny(raw, "eE"); exponentIndex >= 0 {
		exponentText = raw[exponentIndex+1:]
		raw = raw[:exponentIndex]
	}
	var digits strings.Builder
	for i := 0; i < len(raw); i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return value, err
			}
		}
		if raw[i] == '.' {
			value.scale = len(raw) - i - 1
		} else {
			digits.WriteByte(raw[i])
		}
	}
	value.digits = digits.String()
	value.sourceDigits = len(value.digits)
	value, err := value.normalize(ctx)
	if err != nil || value.digits == "0" || exponentText == "" {
		return value, err
	}
	exponent, err := strconv.Atoi(exponentText)
	if err != nil || exponent == -costMaxInt-1 {
		return value, errCostPrecision
	}
	if exponent > 0 && value.scale < -costMaxInt+exponent || exponent < 0 && value.scale > costMaxInt+exponent {
		return value, errCostPrecision
	}
	value.scale -= exponent
	return value, ctx.Err()
}

func (v costDecimal) normalize(ctx context.Context) (costDecimal, error) {
	v.sourceDigits = v.originalDigits()
	first, last := 0, len(v.digits)
	for first < last && v.digits[first] == '0' {
		if first%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return v, err
			}
		}
		first++
	}
	if first == last {
		return costDecimal{digits: "0", sourceDigits: v.originalDigits()}, ctx.Err()
	}
	for last > first && v.digits[last-1] == '0' {
		if last%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return v, err
			}
		}
		last--
	}
	trimmed := len(v.digits) - last
	if v.scale < -costMaxInt+trimmed {
		return v, errCostPrecision
	}
	v.scale -= trimmed
	v.digits = v.digits[first:last]
	return v, ctx.Err()
}

func (v costDecimal) originalDigits() int {
	if v.sourceDigits != 0 {
		return v.sourceDigits
	}
	return len(v.digits)
}

func (v costDecimal) span(scale int) (int, int, error) {
	if v.scale < 0 && scale > costMaxInt+v.scale {
		return 0, 0, errCostPrecision
	}
	shift := scale - v.scale
	if len(v.digits) > costMaxInt-shift {
		return 0, 0, errCostPrecision
	}
	return len(v.digits) + shift, shift, nil
}

func (v costDecimal) add(ctx context.Context, other costDecimal) (costDecimal, error) {
	if err := ctx.Err(); err != nil {
		return v, err
	}
	sourceDigits := max(v.originalDigits(), other.originalDigits())
	if v.digits == "0" {
		other.sourceDigits = sourceDigits
		return other, nil
	}
	if other.digits == "0" {
		v.sourceDigits = sourceDigits
		return v, nil
	}
	scale := max(v.scale, other.scale)
	leftSize, leftShift, err := v.span(scale)
	if err != nil {
		return v, err
	}
	rightSize, rightShift, err := other.span(scale)
	if err != nil {
		return v, err
	}
	if max(leftSize, rightSize)-sourceDigits > costMaxExpansion {
		return v, ErrProjectCostExpansion
	}
	subtract := v.negative != other.negative
	if subtract {
		comparison := leftSize - rightSize
		if comparison == 0 {
			comparison = strings.Compare(v.digits, other.digits)
		}
		if comparison == 0 {
			return costDecimal{digits: "0", sourceDigits: sourceDigits}, nil
		}
		if comparison < 0 {
			v, other = other, v
			leftShift, rightShift = rightShift, leftShift
		}
	}
	var reversed []byte
	carry := 0
	for i := 0; i < max(leftSize, rightSize); i++ {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return v, err
			}
		}
		left, right := v.digit(i-leftShift), other.digit(i-rightShift)
		if subtract {
			digit := left - right - carry
			carry = 0
			if digit < 0 {
				digit, carry = digit+10, 1
			}
			reversed = append(reversed, byte('0'+digit))
		} else {
			digit := left + right + carry
			reversed = append(reversed, byte('0'+digit%10))
			carry = digit / 10
		}
	}
	if carry != 0 {
		if len(reversed) == costMaxInt {
			return v, errCostPrecision
		}
		if len(reversed)+1-sourceDigits > costMaxExpansion {
			return v, ErrProjectCostExpansion
		}
		reversed = append(reversed, byte('0'+carry))
	}
	for i, j := 0, len(reversed)-1; i < j; i, j = i+1, j-1 {
		if i%4096 == 0 {
			if err := ctx.Err(); err != nil {
				return v, err
			}
		}
		reversed[i], reversed[j] = reversed[j], reversed[i]
	}
	return (costDecimal{digits: string(reversed), scale: scale, negative: v.negative, sourceDigits: sourceDigits}).normalize(ctx)
}

func (v costDecimal) digit(position int) int {
	if position < 0 || position >= len(v.digits) {
		return 0
	}
	return int(v.digits[len(v.digits)-1-position] - '0')
}

func (v costDecimal) format(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	var out strings.Builder
	if v.negative {
		out.WriteByte('-')
	}
	inserted := 0
	if v.scale <= 0 {
		inserted = -v.scale
	} else if v.scale >= len(v.digits) {
		inserted = v.scale - len(v.digits)
	}
	if inserted > costMaxExpansion {
		out.WriteString(v.digits)
		out.WriteByte('e')
		out.WriteString(strconv.Itoa(-v.scale))
		return out.String(), ctx.Err()
	}
	zeroes := 0
	if v.scale <= 0 {
		if v.scale < -costMaxInt+len(v.digits)+out.Len() {
			return "", errCostPrecision
		}
		out.WriteString(v.digits)
		zeroes = -v.scale
	} else if v.scale < len(v.digits) {
		point := len(v.digits) - v.scale
		out.WriteString(v.digits[:point])
		out.WriteByte('.')
		out.WriteString(v.digits[point:])
	} else {
		if v.scale > costMaxInt-2-out.Len() {
			return "", errCostPrecision
		}
		out.WriteString("0.")
		zeroes = v.scale - len(v.digits)
	}
	const zeroChunk = "0000000000000000000000000000000000000000000000000000000000000000"
	for zeroes > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n := min(zeroes, len(zeroChunk))
		out.WriteString(zeroChunk[:n])
		zeroes -= n
	}
	if v.scale >= len(v.digits) {
		out.WriteString(v.digits)
	}
	return out.String(), ctx.Err()
}
