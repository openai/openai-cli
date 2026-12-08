package imagemodels

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
)

func TestAccountFindsVisibleImageFamilyIDs(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/models", r.URL.Path)
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "synthetic-project", r.Header.Get("OpenAI-Project"))
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"object":"list","data":[{"id":"text-only","object":"model"},{"id":"gpt-image-next","object":"model"},{"id":"gpt-image-next","object":"model"},{"id":"gpt-image-bad\u001b","object":"model"},{"id":"gpt-image-2.6-flare","object":"model"},{"id":"gpt-image-old","object":"model","shutdown_date":"2020-01-01"}]}`)
	}))
	defer s.Close()
	client := openai.NewClient(option.WithBaseURL(s.URL+"/v1"), option.WithUnsafeAllowHTTP(), option.WithAPIKey("synthetic"))
	results, err := Account(t.Context(), &client.Models, option.WithProject("synthetic-project"))
	require.NoError(t, err)
	require.Len(t, results, 3)
	require.Equal(t, "gpt-image-2.6-flare", results[0].ID)
	require.Equal(t, "gpt-image-next", results[1].ID)
	require.Equal(t, StatusVisible, results[1].Status)
	require.Equal(t, StatusRetired, results[2].Status)
}
