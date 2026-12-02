package images

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestEditPreflightPreservesCustomMultipartGuides(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "")
	for _, tc := range []struct {
		host      string
		wantError bool
	}{{"https://api.openai.com/v1", true}, {"https://custom.example/v1", false}} {
		app := &cli.Command{Flags: []cli.Flag{&cli.StringFlag{Name: "base-url"}}}
		app.Action = func(ctx context.Context, cmd *cli.Command) error {
			err := PreflightEdit(cmd, map[string]any{"image": []string{"source.png"}, "mask": "shape.png", "markup": "layer.png"})
			require.Equal(t, tc.wantError, err != nil)
			return nil
		}
		require.NoError(t, app.Run(context.Background(), []string{"openai", "--base-url", tc.host}))
	}
}
