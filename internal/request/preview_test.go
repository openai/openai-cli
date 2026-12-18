package request

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func previewCommand() *cli.Command {
	cmd := &cli.Command{}
	for _, key := range []string{"model", "input", "temperature", "max_output_tokens", "store", "stream", "metadata", "tools", "background"} {
		cmd.Flags = append(cmd.Flags, &requestflag.Flag[any]{Name: key, BodyPath: key})
	}
	return cmd
}

func TestRedactedBodyControls(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_WEBHOOK_SECRET", "OPENAI_CUSTOM_HEADERS", "OPENAI_BASE_URL"} {
		t.Setenv(name, "")
	}
	cmd := previewCommand()
	body := []byte(`{
		"model":"` + modeldefaults.Responses + `",
		"input":"private","temperature":1.20e-09,"max_output_tokens":9007199254740993,
		"store":false,"stream":true,"metadata":{"key":"private"},
		"tools":["private"],"background":null,"unknown":42
	}`)
	got, err := RedactedBody(cmd, body)
	require.NoError(t, err)
	require.Equal(t, BodyPreview{
		Fields: map[string]any{
			"model":             modeldefaults.Responses,
			"input":             "[redacted]",
			"temperature":       json.Number("1.20e-09"),
			"max_output_tokens": json.Number("9007199254740993"),
			"store":             false,
			"stream":            true,
			"metadata":          "[redacted object]",
			"tools":             "[redacted array]",
			"background":        nil,
		},
		Additional: 1,
	}, got)
	t.Setenv("OPENAI_API_KEY", modeldefaults.Responses)
	t.Setenv("OPENAI_ADMIN_KEY", "9007199254740993")
	got, err = RedactedBody(cmd, body)
	require.NoError(t, err)
	require.Equal(t, "[redacted]", got.Fields["model"])
	require.Equal(t, "[redacted]", got.Fields["max_output_tokens"])
}

func TestRedactedBodyRejectsMalformedObjectsAndMasksUnexpectedTypes(t *testing.T) {
	cmd := previewCommand()
	for _, input := range []string{"null", "[]", `{"input":"private"`, `{}{}`} {
		got, err := RedactedBody(cmd, []byte(input))
		require.EqualError(t, err, "expected a request object")
		require.Empty(t, got)
	}
	body := []byte(`{
		"temperature":"private","model":"private","store":42,"stream":{},
		"input":true,"metadata":["private"],"other":"private"
	}`)
	got, err := RedactedBody(cmd, body)
	require.NoError(t, err)
	require.Equal(t, map[string]any{
		"temperature": "[redacted]",
		"model":       "[redacted]",
		"store":       "[redacted]",
		"stream":      "[redacted object]",
		"input":       "[redacted]",
		"metadata":    "[redacted array]",
	}, got.Fields)
	require.Equal(t, 1, got.Additional)
}

func BenchmarkPreviewLargeString(b *testing.B) {
	cmd := previewCommand()
	body := []byte(`{"input":"` + strings.Repeat("a", 8<<20) + `","temperature":1.25}`)
	b.SetBytes(int64(len(body)))
	for b.Loop() {
		if _, err := RedactedBody(cmd, body); err != nil {
			b.Fatal(err)
		}
	}
}
