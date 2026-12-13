package admin

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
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
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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

func TestAdminPromptEOFUsesOperationOutcome(t *testing.T) {
	_, err := projectSetupPrompt(bufio.NewReader(strings.NewReader("")), io.Discard, "Project name: ")
	require.EqualError(t, err, "Input ended before confirmation. No project was created.")
	var deletes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			deletes.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"key_a","object":"organization.project.api_key","created_at":100,"last_used_at":200}`)
	}))
	defer server.Close()
	client := openai.NewClient(option.WithAdminAPIKey("synthetic-admin"), option.WithBaseURL(server.URL), option.WithUnsafeAllowHTTP())
	cmd := &cli.Command{
		Name: "cleanup", Reader: strings.NewReader("yes"), Flags: []cli.Flag{&cli.BoolFlag{Name: "apply"}},
		ExitErrHandler: func(context.Context, *cli.Command, error) {},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			plan := keyCleanupPlan{ProjectID: "proj_example"}
			_, err := plan.reviewSelectedKey(ctx, cmd, client.Admin.Organization, "key_a", 1000)
			return err
		},
	}
	err = cmd.Run(t.Context(), []string{"cleanup", "--apply"})
	var failure *SetupError
	require.ErrorAs(t, err, &failure)
	require.Equal(t, 3, failure.ExitCode())
	require.EqualError(t, err, "Input ended before confirmation. The CLI did not delete the key.")
	require.Zero(t, deletes.Load())
}

func TestKeyReadFailureCancellation(t *testing.T) {
	private := errors.New("private-marker")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(private)
	failure := keyReadFailure(ctx, private)
	require.ErrorIs(t, failure, context.Canceled)
	require.NotErrorIs(t, failure, private)
	require.NotContains(t, failure.Error(), private.Error())

	failure = keyReadFailure(t.Context(), errors.Join(context.DeadlineExceeded, private))
	require.ErrorIs(t, failure, context.DeadlineExceeded)
	require.NotErrorIs(t, failure, private)
	require.NotContains(t, failure.Error(), private.Error())
}
