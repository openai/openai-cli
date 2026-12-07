package skills

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/require"
)

func TestSkillVersionDiscovery(t *testing.T) {
	const first = `{"data":[{"id":"sv_2","skill_id":"skill_test","version":"2"}],"has_more":true}`
	for _, tt := range []struct {
		name  string
		last  string
		valid bool
	}{
		{"default on next page", `{"data":[{"id":"sv_1","skill_id":"skill_test","version":"1"}],"has_more":false}`, true},
		{"missing default", `{"data":[],"has_more":false}`, false},
		{"wrong skill", `{"data":[{"id":"sv_1","skill_id":"other","version":"1"}],"has_more":false}`, false},
		{"repeated page", first, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.Path != "/skills/skill_test/versions" {
					t.Error("unexpected discovery request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Query().Get("after") {
				case "":
					_, _ = io.WriteString(w, first)
				case "sv_2":
					_, _ = io.WriteString(w, tt.last)
				default:
					t.Error("unexpected pagination cursor")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			client := openai.NewClient(option.WithAPIKey("synthetic"), option.WithBaseURL(server.URL), option.WithHTTPClient(server.Client()))
			versions, err := listVersions(t.Context(), &client, nil, "skill_test", "1")
			if !tt.valid {
				require.Error(t, err)
				require.Empty(t, versions)
				if tt.name == "wrong skill" || tt.name == "repeated page" {
					require.ErrorContains(t, err, "openai skills versions list --help")
				}
				return
			}
			require.NoError(t, err)
			require.Len(t, versions, 2)
			require.Equal(t, "1", versions[1].Version)
		})
	}
}
