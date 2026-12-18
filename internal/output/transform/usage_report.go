package transform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"sort"
	"strings"

	"github.com/openai/openai-cli/internal/jsoncheck"
)

// UsageMetric defines a projected API counter or a reported bucket maximum.
// Field defaults to Name.
type UsageMetric struct {
	Name    string
	Field   string
	Maximum bool
}

// UsageRow is a group-level report projection. A nil ID is unattributed.
// A nil metric value means at least one contributing record lacked that measure.
type UsageRow struct {
	GroupID *string            `json:"group_id"`
	Metrics map[string]*string `json:"metrics"`
}

type usageGroup struct {
	id      string
	present bool
}

type usageTotal struct {
	value   big.Int
	unknown bool
}

// UsageAccumulator sums exact counters across all returned pages.
type UsageAccumulator struct {
	window       reportWindow
	err          error
	object       string
	dimension    string
	metrics      []UsageMetric
	resultFields []string
	totals       map[usageGroup][]usageTotal
}

func NewUsageAccumulator(object, dimension string, metrics []UsageMetric, start, end int64) *UsageAccumulator {
	fields := []string{"object"}
	if dimension != "" {
		fields = append(fields, dimension)
	}
	for _, metric := range metrics {
		fields = append(fields, metricField(metric))
	}
	return &UsageAccumulator{
		window: reportWindow{start: start, end: end}, object: object, dimension: dimension, metrics: metrics, resultFields: fields,
		totals: make(map[usageGroup][]usageTotal),
	}
}

func metricField(metric UsageMetric) string {
	if metric.Field == "" {
		return metric.Name
	}
	return metric.Field
}

// AddPage adds validated records and returns the API continuation information.
func (a *UsageAccumulator) AddPage(ctx context.Context, raw []byte) (more bool, next string, err error) {
	// Metadata can follow the records. Never expose totals from a page
	// subsequently rejected by its envelope or bucket checks.
	if a.err != nil {
		return false, "", a.err
	}
	defer func() {
		if canceled := ctx.Err(); canceled != nil {
			more, next, err = false, "", canceled
		}
		a.err = err
	}()
	if err := jsoncheck.CheckUnicode(ctx, raw); err != nil {
		return false, "", err
	}
	reader := &costJSONReader{ctx: ctx, source: bytes.NewReader(raw)}
	dec := json.NewDecoder(reader)
	page, err := usageObject(dec, []string{"object", "error", "has_more", "next_page"}, "data", func() error {
		return a.addBucket(ctx, dec, raw)
	})
	if err != nil {
		return false, "", err
	}
	if _, err := dec.Token(); err != io.EOF {
		return false, "", errors.New("unexpected data after usage JSON")
	}
	if err := validateReportEnvelope("page", page["object"], page["error"]); err != nil {
		return false, "", err
	}
	var hasMore *bool
	if err := json.Unmarshal(page["has_more"], &hasMore); err != nil || hasMore == nil {
		return false, "", errors.New("usage page requires has_more")
	}
	if cursor := page["next_page"]; cursor != nil {
		if err := json.Unmarshal(cursor, &next); err != nil {
			return false, "", errors.New("invalid usage pagination cursor")
		}
	}
	return *hasMore, next, nil
}

func (a *UsageAccumulator) addBucket(ctx context.Context, dec *json.Decoder, raw []byte) error {
	start := dec.InputOffset()
	hasResults := false
	bucket, err := usageObject(dec, []string{"object", "error", "start_time", "end_time"}, "results", func() error {
		hasResults = true
		return a.addResult(ctx, dec)
	})
	if err != nil {
		return err
	}
	if err := validateReportEnvelope("bucket", bucket["object"], bucket["error"]); err != nil {
		return err
	}
	// InputOffset before the opening brace may include a separator.
	rawBucket := bytes.TrimLeft(raw[start:dec.InputOffset()], ", \t\r\n")
	return a.window.acceptBucket(rawBucket, bucket["start_time"], bucket["end_time"], hasResults)
}

func (a *UsageAccumulator) addResult(ctx context.Context, dec *json.Decoder) error {
	result, err := usageObject(dec, a.resultFields, "", nil)
	if err != nil {
		return err
	}
	var object string
	if err := json.Unmarshal(result["object"], &object); err != nil || object != a.object {
		return errors.New("unexpected usage result object")
	}
	var id *string
	if field := result[a.dimension]; field != nil {
		if err := json.Unmarshal(field, &id); err != nil {
			return errors.New("invalid usage grouping value")
		}
	}
	group := usageGroup{}
	if id != nil {
		group = usageGroup{id: *id, present: true}
	}
	totals := a.totals[group]
	if totals == nil {
		totals = make([]usageTotal, len(a.metrics))
		a.totals[group] = totals
	}
	for index, metric := range a.metrics {
		value := result[metricField(metric)]
		var count *int64
		if value != nil {
			if err := json.Unmarshal(value, &count); err != nil || count != nil && *count < 0 {
				return fmt.Errorf("invalid usage count for %s", metric.Name)
			}
		}
		if count == nil {
			totals[index].unknown = true
			continue
		}
		var exact big.Int
		exact.SetInt64(*count)
		if metric.Maximum {
			if totals[index].value.Cmp(&exact) < 0 {
				totals[index].value.Set(&exact)
			}
		} else {
			totals[index].value.Add(&totals[index].value, &exact)
		}
	}
	return ctx.Err()
}

// Rows returns sorted rows and reports whether any measures are unknown.
func (a *UsageAccumulator) Rows(ctx context.Context) ([]UsageRow, bool, error) {
	if a.err != nil {
		return nil, false, a.err
	}
	groups := make([]usageGroup, 0, len(a.totals))
	for group := range a.totals {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		groups = append(groups, group)
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].present != groups[j].present {
			return !groups[i].present
		}
		return groups[i].id < groups[j].id
	})
	rows := make([]UsageRow, 0, len(groups))
	partial := false
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		row := UsageRow{Metrics: make(map[string]*string, len(a.metrics))}
		if group.present {
			row.GroupID = &group.id
		}
		for index, total := range a.totals[group] {
			metric := a.metrics[index]
			row.Metrics[metric.Name] = nil
			if total.unknown {
				partial = true
				continue
			}
			value := total.value.String()
			row.Metrics[metric.Name] = &value
		}
		rows = append(rows, row)
	}
	return rows, partial, ctx.Err()
}

// UsageTotals combines additive counts within one activity. Separate project
// peaks can occur on different days and cannot establish an organization peak.
func UsageTotals(ctx context.Context, rows []UsageRow, metrics []UsageMetric) (map[string]*string, error) {
	if len(rows) < 2 {
		return nil, nil
	}
	totals := make(map[string]*string, len(metrics))
	for _, metric := range metrics {
		if metric.Maximum {
			return nil, nil
		}
		var sum, count big.Int
		known := true
		totals[metric.Name] = nil
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			value := row.Metrics[metric.Name]
			if value == nil {
				known = false
				break
			}
			if _, ok := count.SetString(*value, 10); !ok {
				return nil, errors.New("invalid usage count")
			}
			sum.Add(&sum, &count)
		}
		if known {
			value := sum.String()
			totals[metric.Name] = &value
		}
	}
	return totals, nil
}

// encoding/json validates ignored values without retaining another copy.
type ignoredUsageValue struct{}

func (*ignoredUsageValue) UnmarshalJSON([]byte) error { return nil }

// Read selected fields and stream a required array, if any. One decoder
// spans the whole page so reads stay cancellable even within large values.
func usageObject(dec *json.Decoder, fields []string, array string, visit func() error) (map[string]json.RawMessage, error) {
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("usage data must be a JSON object")
	}
	result := make(map[string]json.RawMessage, len(fields))
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return nil, errors.New("invalid usage object key")
		}
		if visit != nil && strings.EqualFold(key, array) {
			if _, duplicate := result[array]; duplicate {
				return nil, fmt.Errorf("duplicate usage field %q", array)
			}
			if err := usageArray(dec, visit); err != nil {
				return nil, err
			}
			result[array] = nil
			continue
		}
		var name string
		for _, field := range fields {
			if strings.EqualFold(field, key) {
				name = field
				break
			}
		}
		if name == "" {
			if err := dec.Decode(&ignoredUsageValue{}); err != nil {
				return nil, err
			}
			continue
		}
		if _, duplicate := result[name]; duplicate {
			return nil, fmt.Errorf("duplicate usage field %q", name)
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, err
		}
		result[name] = value
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, present := result[array]; visit != nil && !present {
		return nil, fmt.Errorf("usage data requires %s", array)
	}
	return result, nil
}

func usageArray(dec *json.Decoder, visit func() error) error {
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return errors.New("expected a JSON array")
	}
	for dec.More() {
		if err := visit(); err != nil {
			return err
		}
	}
	_, err := dec.Token()
	return err
}
