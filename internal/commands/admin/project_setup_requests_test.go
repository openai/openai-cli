package admin

import (
	"context"
	"io"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

func TestProjectSetupCredentialReflection(t *testing.T) {
	for _, env := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_WEBHOOK_SECRET"} {
		t.Setenv(env, "")
	}
	t.Setenv("OPENAI_API_KEY", "sk-"+strings.Repeat("a", 48))
	t.Setenv("OPENAI_CUSTOM_HEADERS", "Cookie: variant=a; sid=synthetic-session-token\nAuthorization: Bearer opaque-bearer-secret")
	cmd := &cli.Command{
		Name: "openai", Writer: io.Discard, ErrWriter: io.Discard,
		Flags: []cli.Flag{request.NewRequestHeaderFlag()},
		Action: func(_ context.Context, cmd *cli.Command) error {
			for _, value := range []string{"proj_opaque-api-value", "user_opaque-bearer-secret", "proj_synthetic-session-token", "a", "sk-" + strings.Repeat("a", 48)} {
				require.True(t, containsAdminCredential(cmd, value))
				require.False(t, projectSetupID(cmd, value))
			}
			for _, value := range []string{"sk-workshop", "task-force", "risk-review", "sk-workshop-project-with-a-long-readable-title", "alex@desk-team.com", "proj_alex"} {
				require.False(t, containsAdminCredential(cmd, value))
			}
			for _, value := range []string{"..", "%2e%2e", "proj/bad", "bad\nID", "bad$ID"} {
				require.False(t, projectSetupID(cmd, value))
			}
			return nil
		},
	}
	require.NoError(t, cmd.Run(t.Context(), []string{"openai", "--header", "Api-Key: opaque-api-value"}))
}
