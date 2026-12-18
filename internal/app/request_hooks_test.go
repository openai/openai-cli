package app

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/openai/openai-cli/internal/request"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// Exercise the same command-context bridge as generated actions, with borrowed
// input and no SDK client. Observers see only the final, validated wire body.
func TestRequestHooksReadBeforeObserving(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	t.Setenv(request.UntrustedStdinEnv, "false")
	t.Setenv("OPENAI_MAX_PIPED_INPUT_BYTES", "1024")
	for _, tc := range []struct {
		name, input string
		cancel      bool
	}{
		{"default model", `{"input":"hello"}`, false},
		{"missing input", `{}`, false},
		{"canceled read", `{"input":"hello"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var bodies []string
			source := strings.NewReader(tc.input)
			create := &cli.Command{Name: "create", Action: func(_ context.Context, cmd *cli.Command) error {
				if tc.cancel {
					cancel()
				}
				_, err := flagOptionsWithStdin(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets,
					ApplicationJSON, false, source, func(data []byte) { bodies = append(bodies, string(data)) })
				return err
			}}
			request.EnableRequestFile(create)
			root := &cli.Command{Name: "openai", Writer: io.Discard, ErrWriter: io.Discard,
				Commands: []*cli.Command{{Name: "responses", Commands: []*cli.Command{create}}}}
			ConfigureCommandErrors(root)
			err := root.Run(ctx, []string{"openai", "responses", "create", "--request-file", "-"})
			require.NotContains(t, create.Metadata, requestInputContextKey)
			switch {
			case tc.cancel:
				require.ErrorIs(t, err, context.Canceled)
				require.Equal(t, len(tc.input), source.Len())
				require.Empty(t, bodies)
			case tc.input == "{}":
				var missing *clihelp.MissingInputError
				require.ErrorAs(t, err, &missing)
				require.Contains(t, missing.Message, "Add --input")
				require.Empty(t, bodies)
			default:
				require.NoError(t, err)
				require.Len(t, bodies, 1)
				var params map[string]any
				require.NoError(t, json.Unmarshal([]byte(bodies[0]), &params))
				require.Equal(t, map[string]any{"input": "hello", "model": modeldefaults.Responses}, params)
			}
		})
	}
}
