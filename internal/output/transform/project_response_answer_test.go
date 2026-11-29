package transform

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/readable"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestProjectResponseAnswer(t *testing.T) {
	route := Route{"(resource) responses > (method) create", OutputResponse}
	const reasoning = `{"id":"rs_fixture","type":"reasoning","summary":[]}`
	const message = `{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","phase":"final_answer","content":[{"type":"output_text","text":"  Answer\nSecond line","annotations":[ ],"logprobs":null}]}`
	const prefix = `{"id":"resp_fixture","object":"response","status":"completed","model":"fixture-model","usage":{"total_tokens":9007199254740993},"future":null,"output":[`
	const suffix = `]}`
	answer, err := ProjectResponseAnswer(t.Context(), gjson.Parse(prefix+reasoning+","+message+suffix), route)
	require.NoError(t, err)
	require.Equal(t, "  Answer\nSecond line", answer.Text)
	require.Equal(t, "resp_fixture", answer.ID)
	require.Equal(t, "fixture-model", answer.Model)
	require.Equal(t, `{"usage":{"total_tokens":9007199254740993},"future":null}`, answer.Details.Raw)
	withNormalStatus := prefix + message + `],"error":null,"incomplete_details":null}`
	withStatus, err := ProjectResponseAnswer(t.Context(), gjson.Parse(withNormalStatus), route)
	require.NoError(t, err)
	require.Equal(t, answer, withStatus)

	withDates := prefix + message + `],"created_at":1781135168.123456789,"completed_at":1781135169,"metadata":{"created_at":1781135168}}`
	dates, err := ProjectResponseAnswer(t.Context(), gjson.Parse(withDates), route)
	require.NoError(t, err)
	require.Equal(t, answer.Text, dates.Text)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1781135168, 123456789)), dates.Details.Get("created_at").Str)
	require.Equal(t, readable.LocalTimestamp(time.Unix(1781135169, 0)), dates.Details.Get("completed_at").Str)
	require.Equal(t, "1781135168", dates.Details.Get("metadata.created_at").Raw)
	require.Equal(t, "9007199254740993", dates.Details.Get("usage.total_tokens").Raw)
	require.False(t, dates.Details.Get("output").Exists())

	for _, tc := range []struct{ name, raw string }{
		{"nonterminal", strings.Replace(prefix+message+suffix, `"status":"completed"`, `"status":"incomplete"`, 1)},
		{"error", strings.Replace(prefix+message+suffix, `"future":null`, `"error":{"message":"visible"}`, 1)},
		{"duplicate model", prefix + message + `],"model":"other"}`},
		{"duplicate object", prefix + message + `],"object":"other","created_at":1781135168}`},
		{"tool call", prefix + message + `,{"type":"function_call","name":"lookup"}` + suffix},
		{"reasoning content", prefix + strings.Replace(reasoning, `[]`, `[{"text":"detail"}]`, 1) + "," + message + suffix},
		{"second answer", prefix + message + "," + message + suffix},
		{"refusal", prefix + strings.Replace(message, `"output_text"`, `"refusal"`, 1) + suffix},
		{"annotations", prefix + strings.Replace(message, `[ ]`, `[{"type":"url_citation"}]`, 1) + suffix},
		{"structured output", prefix + message + `],"text":{"format":{"type":"json_schema","name":"fixture"}}}`},
		{"duplicate format", prefix + message + `],"text":{"format":{"type":"text","type":"json_schema"}}}`},
		{"malformed annotations", prefix + strings.Replace(message, `[ ]`, `{}`, 1) + suffix},
		{"duplicate text", prefix + strings.Replace(message, `"logprobs":null`, `"text":"other"`, 1) + suffix},
		{"unexpected message ID", prefix + strings.Replace(message, `"msg_fixture"`, `{"extra":1}`, 1) + suffix},
		{"commentary", prefix + strings.Replace(message, `"final_answer"`, `"commentary"`, 1) + suffix},
		{"malformed JSON", prefix + message},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer, err := ProjectResponseAnswer(t.Context(), gjson.Parse(tc.raw), route)
			require.NoError(t, err)
			require.Empty(t, answer)
		})
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = ProjectResponseAnswer(ctx, gjson.Parse(prefix+message+suffix), route)
	require.ErrorIs(t, err, context.Canceled)
}
