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
	if err := jsoncheck.CheckUnicode(ctx, raw); err != nil {
		return false, "", err
	}
	page, err := usageObject(ctx, raw, "object", "error", "data", "has_more", "next_page")
	if err != nil {
		return false, "", err
	}
	if err := validateReportEnvelope("page", page["object"], page["error"]); err != nil {
		return false, "", err
	}
	var more *bool
	var next *string
	data, err := usageArray(ctx, page["data"])
	if err != nil {
		return false, "", fmt.Errorf("invalid usage page data: %w", err)
	}
	if err := json.Unmarshal(page["has_more"], &more); err != nil || more == nil {
		return false, "", errors.New("usage page requires has_more")
	}
	if raw := page["next_page"]; raw != nil {
		if err := json.Unmarshal(raw, &next); err != nil {
			return false, "", errors.New("invalid usage pagination cursor")
		}
	}
	for _, rawBucket := range data {
		bucket, err := usageObject(ctx, rawBucket, "object", "error", "results", "start_time", "end_time")
		if err != nil {
			return false, "", err
		}
		if err := validateReportEnvelope("bucket", bucket["object"], bucket["error"]); err != nil {
			return false, "", err
		}
		results, err := usageArray(ctx, bucket["results"])
		if err != nil {
			return false, "", fmt.Errorf("invalid usage bucket results: %w", err)
		}
		if err := a.window.acceptBucket(rawBucket, bucket["start_time"], bucket["end_time"], len(results) > 0); err != nil {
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

func (a *UsageAccumulator) addResult(ctx context.Context, raw []byte) error {
	result, err := usageObject(ctx, raw, a.resultFields...)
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

// Decode only report fields and reject duplicate spellings for those fields.
func usageObject(ctx context.Context, raw []byte, fields ...string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(&costJSONReader{ctx: ctx, source: bytes.NewReader(raw)})
	first, err := decoder.Token()
	if err != nil || first != json.Delim('{') {
		return nil, errors.New("usage data must be a JSON object")
	}
	result := make(map[string]json.RawMessage, len(fields))
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, errors.New("invalid usage object key")
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		for _, field := range fields {
			if strings.EqualFold(field, key) {
				if _, duplicate := result[field]; duplicate {
					return nil, fmt.Errorf("duplicate usage field %q", field)
				}
				result[field] = value
				break
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after usage JSON")
	}
	return result, ctx.Err()
}

func usageArray(ctx context.Context, raw []byte) ([]json.RawMessage, error) {
	decoder := json.NewDecoder(&costJSONReader{ctx: ctx, source: bytes.NewReader(raw)})
	var records []json.RawMessage
	if err := decoder.Decode(&records); err != nil {
		return nil, err
	}
	if records == nil {
		return nil, errors.New("expected a JSON array")
	}
	return records, ctx.Err()
}
