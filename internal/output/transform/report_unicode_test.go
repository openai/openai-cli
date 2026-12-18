package transform

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReportUnicodeIdentity(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
	}{
		{"invalid UTF-8", "\xff", ""},
		{"unpaired high", `\ud800`, ""},
		{"unpaired low", `\udcff`, ""},
		{"broken pair", `\ud834\\uDD1E`, ""},
		{"valid pair", `\ud834\uDD1E`, "𝄞"},
		{"literal replacement", "�", "�"},
		{"escaped replacement", `\uFFFD`, "�"},
		{"escaped backslash", `\\ud800`, `\ud800`},
	} {
		for _, field := range []string{"project_id", "line_item", "currency", "usage_group", "usage_cursor", "cost_cursor"} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				value := `"key_` + tc.raw + `"`
				label, currency, group, next := `"proj"`, `"usd"`, "project_id", `"next"`
				var cost *CostAccumulator
				var usage *UsageAccumulator
				switch field {
				case "project_id", "usage_group":
					label = value
				case "line_item":
					group, label = "line_item", value
				case "currency":
					currency = value
				default:
					next = value
				}
				var add func(context.Context, []byte) (bool, string, error)
				var result string
				if field == "usage_group" || field == "usage_cursor" {
					usage = NewUsageAccumulator("organization.usage.completions.result", group, []UsageMetric{{Name: "num_model_requests"}}, 1, 2)
					result = fmt.Sprintf(`{"object":"organization.usage.completions.result","%s":%s,"num_model_requests":1}`, group, label)
					add = usage.AddPage
				} else {
					groupBy := CostByProject
					if field == "line_item" {
						groupBy = CostByLineItem
					}
					cost = NewCostAccumulator(groupBy, 1, 2)
					result = fmt.Sprintf(`{"object":"organization.costs.result","%s":%s,"amount":{"currency":%s,"value":1}}`, group, label, currency)
					add = cost.AddPage
				}
				page := fmt.Sprintf(`{"data":[{"results":[%s]}],"has_more":true,"next_page":%s}`, result, next)
				more, cursor, err := add(t.Context(), []byte(page))
				if tc.want == "" {
					require.Error(t, err)
					require.False(t, more)
					require.Empty(t, cursor)
					return
				}
				require.NoError(t, err)
				require.True(t, more)
				got := cursor
				if usage != nil && field == "usage_group" {
					rows, _, err := usage.Rows(t.Context())
					require.NoError(t, err)
					got = *rows[0].GroupID
				} else if cost != nil && field != "cost_cursor" {
					rows, err := cost.Rows(t.Context())
					require.NoError(t, err)
					got = *rows[0].Label
					if field == "currency" {
						got = rows[0].Currency
					}
				}
				require.Equal(t, "key_"+tc.want, got)
			})
		}
	}
}
