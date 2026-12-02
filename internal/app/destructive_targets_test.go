package app

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

func TestDestructiveTargetAliasesAndScopes(t *testing.T) {
	for _, route := range []string{
		"projects users roles delete", "admin projects users roles delete",
		"admin organization projects users roles delete", "admin:organization:projects:users:roles delete",
	} {
		t.Run(route, func(t *testing.T) {
			command := &cli.Command{Name: "delete", Flags: []cli.Flag{
				&cli.StringFlag{Name: "project-id"}, &cli.StringFlag{Name: "user-id"}, &cli.StringFlag{Name: "role-id"},
			}, Action: func(_ context.Context, cmd *cli.Command) error {
				req, err := http.NewRequest(http.MethodDelete, "https://mock.invalid/custom/prefix/", nil)
				require.NoError(t, err)
				target, err := lookupDestructiveTarget(cmd, req)
				require.NoError(t, err)
				require.Equal(t, "Remove", target.Verb)
				require.Equal(t, "Removed", target.Past)
				require.Equal(t, "role role_1 from user usr_2 in project proj_3", target.Target)
				value := gjson.Parse(`{"deleted":true,"object":"user.role.deleted"}`)
				require.True(t, target.matchesResponse(value) && target.completed(value))
				require.False(t, target.matchesResponse(gjson.Parse(`{"deleted":true,"object":"user.role.deleted","role_id":"role_other"}`)))
				return nil
			}}
			root := &cli.Command{Name: "openai", Commands: []*cli.Command{
				{Name: adminResource + "projects", Category: "API RESOURCE"},
				{Name: adminResource + "projects:users:roles", Category: "API RESOURCE", Commands: []*cli.Command{command}},
			}}
			commands.ConfigureSubgroups(root)
			commands.ConfigureTasks(root)
			args := append([]string{"openai"}, strings.Fields(route)...)
			args = append(args, "--role-id", "role_1", "--user-id", "usr_2", "--project-id", "proj_3")
			require.NoError(t, root.Run(context.Background(), args))
		})
	}
}

func TestDestructiveOrgLimitUsesOutgoingOrganization(t *testing.T) {
	action := &cli.Command{Name: "delete", Action: func(_ context.Context, cmd *cli.Command) error {
		req, err := http.NewRequest(http.MethodDelete, "https://mock.invalid/custom/base/", nil)
		require.NoError(t, err)
		req.Header.Set("OpenAI-Organization", "org other\x1b")
		target, err := lookupDestructiveTarget(cmd, req)
		require.NoError(t, err)
		require.Equal(t, `hard spend limit for organization "org other\x1b"`, target.Target)
		return nil
	}}
	root := &cli.Command{Name: "openai", Commands: []*cli.Command{{Name: adminResource + "spend-limit", Commands: []*cli.Command{action}}}}
	require.NoError(t, root.Run(context.Background(), []string{"openai", adminResource + "spend-limit", "delete"}))
}

func TestDestructiveCertificateTargetsUseTheOutgoingBody(t *testing.T) {
	body := `{"certificate_ids":["cert_one","cert_two\u001bX"]}`
	req, err := http.NewRequest(http.MethodPost, "https://mock.invalid/custom/base", strings.NewReader(body))
	require.NoError(t, err)
	ids, err := certificatesToDeactivate(req)
	require.NoError(t, err)
	require.Equal(t, []string{"cert_one", "cert_two\x1bX"}, ids)
	require.NotContains(t, displayDestructiveID(ids[1]), "\x1b")
	original, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	require.Equal(t, body, string(original))
	for _, invalid := range []string{`{}`, `{"certificate_ids":[]}`, `{"certificate_ids":[null]}`, `{"certificate_ids":[4]}`} {
		req, err := http.NewRequest(http.MethodPost, "https://mock.invalid", strings.NewReader(invalid))
		require.NoError(t, err)
		_, err = certificatesToDeactivate(req)
		require.Error(t, err)
	}
}

func TestDestructiveResponseEvidence(t *testing.T) {
	for _, tc := range []struct {
		receipt, field, id, json string
		ok                       bool
	}{
		{"", "id", "a", `{"deleted":true,"id":"a","status":"failed"}`, false},
		{"", "id", "a", `{"deleted":true,"id":"a","status":"queued"}`, false},
		{"", "id", "a", `{"deleted":true,"id":"a","status":"in_progress"}`, false},
		{"", "id", "a", `{"deleted":true,"deleted":false,"id":"a"}`, false},
		{"", "id", "a", `{"deleted":true,"id":"a","error":{"message":"error"}}`, false},
		{"version", "version", "2", `{"id":"sku","deleted":true,"version":"2","skill_id":"wrong"}`, false},
		{"version", "version", "2", `{"id":"sku","deleted":true,"version":"2","skill_id":"skill_a"}`, true},
		{"", "id", "a", `{"deleted":true,"id":"a"}`, true},
		{"", "id", "a", `{"deleted":true,"id":"b"}`, false},
		{"", "id", "a", `{"deleted":"true","id":"a"}`, false},
		{"", "id", "a", `{"deleted":true}`, false},
		{"version", "version", "2", `{"id":"skillver_abc","deleted":true,"version":"2"}`, true},
		{"version", "version", "2", `{"id":"2","deleted":true,"version":"1"}`, false},
		{"group.user.deleted", "id", "user_1", `{"object":"group.user.deleted","deleted":true}`, true},
		{"group.user.deleted", "id", "user_1", `{"object":"group.user.deleted","deleted":true,"id":"wrong"}`, false},
		{"certificate.deleted", "id", "a", `{"object":"certificate.deleted","id":"a"}`, true},
		{"certificate.deleted", "id", "a", `{"object":"certificate.deleted","id":"a","deleted":false}`, false},
		{"cancelled", "id", "b", `{"id":"b","status":"cancelling"}`, false},
		{"cancelled", "id", "b", `{"id":"b","status":"cancelled"}`, true},
		{"archived", "id", "p", `{"id":"p","status":"active"}`, false},
		{"archived", "id", "p", `{"id":"p","status":"archived"}`, true},
		{"conversation", "id", "c", `{"id":"c","object":"conversation"}`, true},
		{"conversation", "id", "c", `{"id":"i","object":"conversation"}`, false},
	} {
		target := destructiveTarget{ID: tc.id, IDField: tc.field, receipt: tc.receipt, scope: map[string]string{"skill_id": "skill_a"}}
		value := gjson.Parse(tc.json)
		require.Equal(t, tc.ok, target.matchesResponse(value) && target.completed(value), "%s %s", tc.receipt, tc.json)
	}
}

func TestDestructiveObjectDiscriminators(t *testing.T) {
	for _, tc := range []struct{ route, object string }{
		{"skills/delete", "skill.deleted"}, {"files/delete", "file"},
		{"audio:voice-consents/delete", "audio.voice_consent"},
	} {
		spec := destructiveActions[tc.route]
		target := destructiveTarget{ID: "a", IDField: "id", receipt: spec.receipt, objectType: spec.objectType}
		require.True(t, target.matchesResponse(gjson.Parse(`{"id":"a","deleted":true,"object":"`+tc.object+`"}`)), tc.route)
		require.False(t, target.matchesResponse(gjson.Parse(`{"id":"a","deleted":true,"object":"error"}`)), tc.route)
	}
}

// The generated tree imports app, so the integration test inspects the policy
// from app_test; keep this view private to the test build.
func DestructiveSubjectsForTest() map[string]string {
	subjects := make(map[string]string, len(destructiveActions))
	for route, action := range destructiveActions {
		subjects[route] = action.subject
	}
	return subjects
}
