package app

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestStoredCompletionChoiceSearch(t *testing.T) {
	const calls = `{"tool_calls":[{"id":"a","function":{"name":"lookup","arguments":"first"}},{"id":"b","custom":{"name":"run","input":"second"}}]}`
	for _, tc := range []struct {
		name, message string
		filter        storedCompletionFilters
		want          bool
	}{
		{"same custom call", calls, storedCompletionFilters{tool: "run", call: "second"}, true},
		{"different calls", calls, storedCompletionFilters{tool: "lookup", call: "second"}, false},
		{"name substring", calls, storedCompletionFilters{call: "ook"}, true},
		{"legacy", `{"function_call":{"name":"run","arguments":"Second"}}`, storedCompletionFilters{tool: "run", call: "second"}, true},
		{"text parts", `{"content":[{"type":"text","text":"A.B"}]}`, storedCompletionFilters{output: "a.b"}, true},
		{"literal text", `{"content":"A0B"}`, storedCompletionFilters{output: "a.b"}, false},
		{"image", `{"content_parts":[{"type":"image_url","image_url":{"url":"skip"}}]}`, storedCompletionFilters{output: "skip"}, false},
		{"transcript", `{"audio":{"transcript":"SPOKEN","data":"not text"}}`, storedCompletionFilters{output: "spoken"}, true},
		{"audio bytes", `{"audio":{"data":"not text"}}`, storedCompletionFilters{output: "not text"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			choices := gjson.Parse(`[{"message":` + tc.message + `}]`)
			match, err := tc.filter.matchesChoices(choices)
			require.NoError(t, err)
			require.Equal(t, tc.want, match)
		})
	}
}

func TestStoredCompletionMalformedFilterInputs(t *testing.T) {
	start := int64(0)
	for _, tc := range []struct {
		item   string
		filter storedCompletionFilters
	}{
		{`{}`, storedCompletionFilters{from: &start}},
		{`{"created":"123"}`, storedCompletionFilters{to: &start}},
		{`{"created":1.1}`, storedCompletionFilters{from: &start}},
		{`{"created":9223372036854775808}`, storedCompletionFilters{from: &start}},
		{`{}`, storedCompletionFilters{output: "needle"}},
		{`{"choices":[{}]}`, storedCompletionFilters{tool: "demo"}},
		{`{"choices":[{"message":{"tool_calls":{}}}]}`, storedCompletionFilters{tool: "demo"}},
		{`{"choices":[{"message":{"function_call":12}}]}`, storedCompletionFilters{tool: "demo"}},
	} {
		match, err := tc.filter.matches(&storedCompletionRecords{ctx: t.Context()}, gjson.Parse(tc.item))
		require.Error(t, err, tc.item)
		require.False(t, match)
	}
}

func TestStoredCompletionCancelBufferedRecords(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	records := storedCompletionRecords{ctx: ctx, done: true, items: gjson.Parse(`[{"id":"a"},{"id":"b"}]`).Array()}
	require.True(t, records.Next())
	cancel()
	require.False(t, records.Next())
	require.ErrorIs(t, records.Err(), context.Canceled)
}
