package mocktest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMockCLIUsesOnlyFixtureCredentials(t *testing.T) {
	t.Setenv("OPENAI_CUSTOM_HEADERS", "X-Test-Gateway: synthetic-custom-header")
	t.Setenv("OPENAI_API_KEY", "synthetic-ambient-key")
	t.Setenv("OPENAI_ORG_ID", "synthetic-org")
	t.Setenv("OPENAI_PROJECT_ID", "synthetic-project")

	headers := make(chan http.Header, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case headers <- r.Header.Clone():
		default:
			t.Error("unexpected extra mock request")
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"fixture-model","object":"model","created":1,"owned_by":"test"}`)
	}))
	defer server.Close()
	original := mockServerURL
	defer func() { mockServerURL = original }()
	var err error
	mockServerURL, err = url.Parse(server.URL)
	require.NoError(t, err)

	TestRunMockTestWithFlags(t, "--api-key", "fixture-key", "models", "retrieve", "--model", "fixture-model")
	select {
	case got := <-headers:
		require.Equal(t, "Bearer fixture-key", got.Get("Authorization"))
		require.Empty(t, got.Get("X-Test-Gateway"))
		require.Empty(t, got.Get("OpenAI-Organization"))
		require.Empty(t, got.Get("OpenAI-Project"))
	default:
		t.Fatal("expected a request to the mock server")
	}
}
