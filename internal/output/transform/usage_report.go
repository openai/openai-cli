package transform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/tidwall/gjson"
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
func (a *UsageAccumulator) AddPage(ctx context.Context, raw []byte) (bool, string, error) {
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	// Validate the whole document once. The projections below use views of
	// the page and deliberately skip fields we do not consume.
	if !json.Valid(raw) {
		return false, "", errors.New("invalid usage JSON")
	}
	if err := ctx.Err(); err != nil {
		return false, "", err
	}
	page, err := usageObject(ctx, usageValue{raw, string(raw)}, "object", "error", "data", "has_more", "next_page")
	if err != nil {
		return false, "", err
	}
	if err := validateReportEnvelope("page", page["object"].raw, page["error"].raw); err != nil {
		return false, "", err
	}
	var more *bool
	var next *string
	data, err := usageArray(ctx, page["data"])
	if err != nil {
		return false, "", fmt.Errorf("invalid usage page data: %w", err)
	}
	if err := json.Unmarshal(page["has_more"].raw, &more); err != nil || more == nil {
		return false, "", errors.New("usage page requires has_more")
	}
	if raw := page["next_page"].raw; raw != nil {
		if err := json.Unmarshal(raw, &next); err != nil {
			return false, "", errors.New("invalid usage pagination cursor")
		}
	}
	for _, rawBucket := range data {
		bucket, err := usageObject(ctx, rawBucket, "object", "error", "results", "start_time", "end_time")
		if err != nil {
			return false, "", err
		}
		if err := validateReportEnvelope("bucket", bucket["object"].raw, bucket["error"].raw); err != nil {
			return false, "", err
		}
		results, err := usageArray(ctx, bucket["results"])
		if err != nil {
			return false, "", fmt.Errorf("invalid usage bucket results: %w", err)
		}
		if err := a.window.acceptBucket(rawBucket.raw, bucket["start_time"].raw, bucket["end_time"].raw, len(results) > 0); err != nil {
			return false, "", err
		}
		for _, rawResult := range results {
			if err := a.addResult(ctx, rawResult); err != nil {
				return false, "", err
			}
		}
	}
	if next == nil {
		return *more, "", ctx.Err()
	}
	return *more, *next, ctx.Err()
}

func (a *UsageAccumulator) addResult(ctx context.Context, raw usageValue) error {
	result, err := usageObject(ctx, raw, a.resultFields...)
	if err != nil {
		return err
	}
	var object string
	if err := json.Unmarshal(result["object"].raw, &object); err != nil || object != a.object {
		return errors.New("unexpected usage result object")
	}
	var id *string
	if field := result[a.dimension].raw; field != nil {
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
		value := result[metricField(metric)].raw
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

// Keep one string for gjson traversal and a view of the same bytes for
// exact scalar decoding and bucket digests. Neither outlives AddPage.
type usageValue struct {
	raw  []byte
	text string
}

func (v usageValue) child(item gjson.Result) usageValue {
	return usageValue{v.raw[item.Index : item.Index+len(item.Raw)], item.Raw}
}

// Decode only report fields and reject duplicate spellings for those fields.
func usageObject(ctx context.Context, value usageValue, fields ...string) (map[string]usageValue, error) {
	obj := gjson.Parse(value.text)
	if !obj.IsObject() {
		return nil, errors.New("usage data must be a JSON object")
	}
	result := make(map[string]usageValue, len(fields))
	var err error
	obj.ForEach(func(key, item gjson.Result) bool {
		if err = ctx.Err(); err != nil {
			return false
		}
		for _, field := range fields {
			if strings.EqualFold(field, key.Str) {
				if _, duplicate := result[field]; duplicate {
					err = fmt.Errorf("duplicate usage field %q", field)
					return false
				}
				result[field] = value.child(item)
				break
			}
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return result, ctx.Err()
}

func usageArray(ctx context.Context, value usageValue) ([]usageValue, error) {
	array := gjson.Parse(value.text)
	if !array.IsArray() {
		return nil, errors.New("expected a JSON array")
	}
	var records []usageValue
	array.ForEach(func(_, item gjson.Result) bool {
		if ctx.Err() != nil {
			return false
		}
		records = append(records, value.child(item))
		return true
	})
	return records, ctx.Err()
}
