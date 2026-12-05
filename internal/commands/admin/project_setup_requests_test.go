package admin

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v3/option"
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

func TestProjectSetupCreateDoesNotReplayOnReusedConnection(t *testing.T) {
	var creates atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/warm" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.Method != http.MethodPost || r.URL.Path != "/organization/projects" || r.Header.Get("Idempotency-Key") != "setup-key" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		creates.Add(1)
		panic(http.ErrAbortHandler)
	}))
	t.Cleanup(server.Close)
	// A caller's idempotency header can make net/http resend a POST on a reused connection.
	client := server.Client()
	warm, err := client.Get(server.URL + "/warm")
	require.NoError(t, err)
	require.NoError(t, warm.Body.Close())
	t.Setenv("OPENAI_BASE_URL", server.URL)
	t.Setenv("OPENAI_CUSTOM_HEADERS", "Idempotency-Key: setup-key")
	cmd := &cli.Command{Name: "setup", Metadata: map[string]any{request.MTLSHTTPClientMetadata: client}}
	opts := Options{DefaultRequestOptions: func(*cli.Command) []option.RequestOption {
		return []option.RequestOption{option.WithAdminAPIKey("synthetic-admin")}
	}}
	_, err = executeProjectSetup(t.Context(), cmd, opts, projectSetupInput{Name: "Demo"})
	require.ErrorContains(t, err, "Check the project list before retrying.")
	require.EqualValues(t, 1, creates.Load())
}
