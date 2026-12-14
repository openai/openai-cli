package inventory

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

func runStorageProbe(t *testing.T, transport countingTransport, args ...string) []StorageCheck {
	t.Helper()
	client := &http.Client{Transport: transport}
	policy := Options{DefaultRequestOptions: func(cmd *cli.Command) []option.RequestOption {
		return request.DefaultOptions(cmd, "test")
	}}
	var results []StorageCheck
	cmd := &cli.Command{
		Name: "openai", Writer: io.Discard, ErrWriter: io.Discard,
		Metadata: map[string]any{request.MTLSHTTPClientMetadata: client},
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "api-key"}, &cli.StringFlag{Name: "admin-api-key"},
			&cli.StringFlag{Name: "project"}, &cli.BoolFlag{Name: "debug"}, request.NewRequestHeaderFlag(),
		},
		Action: func(ctx context.Context, current *cli.Command) error {
			if err := request.ConfigureProjectContext(ctx, current); err != nil {
				return err
			}
			results = CheckStorage(ctx, current, policy, "proj_example")
			return nil
		},
	}
	if err := cmd.Run(t.Context(), append([]string{"openai"}, args...)); err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Resource != "files" || results[1].Resource != "vector_stores" {
		t.Fatalf("unexpected checks: %+v", results)
	}
	return results
}

func storageEnvironment(t *testing.T) {
	t.Helper()
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid/")
	t.Setenv("OPENAI_ADMIN_KEY", "synthetic-admin")
	t.Setenv("OPENAI_API_KEY", "synthetic-project")
	t.Setenv("OPENAI_CUSTOM_HEADERS", "")
	t.Setenv("OPENAI_PROJECT_ID", "")
	t.Setenv("OPENAI_ORG_ID", "")
}

func TestCheckStorageBoundaries(t *testing.T) {
	const empty = `{"object":"list","data":[],"has_more":false}`
	const more = `{"object":"list","data":[{"object":"file","id":"file_a"}],"last_id":"file_a","has_more":true}`
	for _, tc := range []struct {
		name           string
		code           int
		body           string
		status, reason string
	}{
		{"empty", 200, empty, "missing", ""},
		{"more pages", 200, more, "present", ""},
		{"partial content", 206, empty, "unknown", "request_failed"},
		{"redirect", 302, empty, "unknown", "request_failed"},
		{"denied", 403, empty, "unknown", "access_denied"},
		{"unsupported", 405, empty, "unknown", "unsupported"},
		{"truncated", 200, empty, "unknown", "request_failed"},
		{"missing marker", 200, `{"object":"list","data":[]}`, "unknown", "invalid_page"},
		{"unexpected next", 200, `{"object":"list","data":[],"has_more":false,"next":"more"}`, "unknown", "invalid_page"},
		{"conflicting cursor", 200, `{"object":"list","data":[],"has_more":false,"first_id":"file_a"}`, "unknown", "invalid_page"},
		{"error in success", 200, `{"object":"list","data":[],"has_more":false,"error":{}}`, "unknown", "invalid_page"},
		{"duplicate fields", 200, `{"object":"list","data":[],"data":[],"has_more":false}`, "unknown", "invalid_page"},
		{"trailing data", 200, empty + empty, "unknown", "invalid_page"},
		{"extra row", 200, `{"object":"list","data":[{"object":"file","id":"a"},{"object":"file","id":"b"}],"has_more":false}`, "unknown", "invalid_page"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storageEnvironment(t)
			var calls int
			fileBody := &countingBody{Reader: strings.NewReader(tc.body)}
			if tc.name == "truncated" {
				fileBody.Reader = io.MultiReader(fileBody.Reader, iotest.ErrReader(io.ErrUnexpectedEOF))
			}
			storeBody := &countingBody{Reader: strings.NewReader(`{"object":"list","data":[{"object":"vector_store","id":"vs_a"}],"has_more":false}`)}
			results := runStorageProbe(t, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != http.MethodGet || req.URL.RawQuery != "limit=1" || req.Header.Get("OpenAI-Project") != "proj_example" || req.Header.Get("Authorization") != "Bearer synthetic-override" {
					t.Fatal("unexpected method, query, project, or credential")
				}
				response := &http.Response{StatusCode: 200, Header: make(http.Header), Body: storeBody, Request: req}
				switch req.URL.Path {
				case "/files":
					response.StatusCode, response.Body = tc.code, fileBody
					response.Header.Set("Location", "/unexpected")
				case "/vector_stores":
				default:
					t.Fatal("unexpected storage request")
				}
				return response, nil
			}, "--api-key=synthetic-override", "--debug=false")
			expectedHTTP := tc.code
			if tc.code == 200 {
				expectedHTTP = 0
			}
			if calls != 2 || !fileBody.closed || !storeBody.closed || results[0].Status != tc.status || results[0].Reason != tc.reason || results[0].HTTPStatus != expectedHTTP || results[1].Status != "present" {
				t.Fatalf("calls %d, checks %+v", calls, results)
			}
		})
	}
}

func TestCheckStorageRejectsMixedCredentials(t *testing.T) {
	for _, tc := range []struct {
		name, key, headers, arg, reason string
	}{
		{"absent", "", "", "", "project_credential_required"},
		{"identical", "synthetic-admin", "", "", "project_credential_required"},
		{"admin prefix", "sk-admin-fake", "", "", "project_credential_required"},
		{"admin override", "project-key", "", "--admin-api-key=project-key", "project_credential_required"},
		{"flag override", "project-key", "", "--header=Authorization: Bearer example", "unsupported_context"},
		{"inherited override", "project-key", "Authorization: Bearer example", "", "unsupported_context"},
		{"conflicting project", "project-key", "", "--header=OpenAI-Project: proj_other", "project_context_conflict"},
		{"project alias in environment", "project-key", "OpenAI_Project: proj_other", "", "unsupported_context"},
		{"organization alias in environment", "project-key", "OpenAI_Organization: org_other", "", "unsupported_context"},
		{"project alias flag", "project-key", "", "--header=OPENAI_PROJECT: proj_other", "unsupported_context"},
		{"organization alias flag", "project-key", "", "--header=openai_organization: org_other", "unsupported_context"},
		{"gateway key", "project-key", "x-api-key: synthetic-gateway", "", "unsupported_context"},
		{"gateway key alias", "project-key", "x_api_key: synthetic-gateway", "", "unsupported_context"},
		{"gateway auth token", "project-key", "X-Auth-Token: synthetic-gateway", "", "unsupported_context"},
		{"gateway authorization", "project-key", "", "--header=X-Authorization: Bearer synthetic-gateway", "unsupported_context"},
		{"gateway token", "project-key", "X-Token: synthetic-gateway", "", "unsupported_context"},
		{"custom admin header", "project-key", "Example: Bearer synthetic-admin", "", "unsupported_context"},
		{"debug", "project-key", "", "--debug", "unsupported_context"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storageEnvironment(t)
			t.Setenv("OPENAI_API_KEY", tc.key)
			t.Setenv("OPENAI_CUSTOM_HEADERS", tc.headers)
			var args []string
			if tc.arg != "" {
				args = append(args, tc.arg)
			}
			results := runStorageProbe(t, func(req *http.Request) (*http.Response, error) {
				t.Fatal("unexpected storage request")
				return nil, nil
			}, args...)
			for _, check := range results {
				if check.Status != "unknown" || check.Reason != tc.reason {
					t.Fatalf("unexpected check: %+v", check)
				}
			}
		})
	}
}

func TestCheckStorageProjectEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, envelope, record, header, want string
	}{
		{"empty with matching scope", `"project_id":"proj_example",`, "", "proj_example", "missing"},
		{"empty with conflicting scope", `"project_id":"proj_other",`, "", "", "unknown"},
		{"empty with null scope", `"project_id":null,`, "", "", "unknown"},
		{"empty with malformed scope", `"project_id":123,`, "", "", "unknown"},
		{"empty with conflicting header", "", "", "proj_other", "unknown"},
		{"matching row", `"project_id":"proj_example",`, `"proj_example"`, "", "present"},
		{"conflicting row", `"project_id":"proj_example",`, `"proj_other"`, "", "unknown"},
		{"conflicting envelope", `"project_id":"proj_other",`, `"proj_example"`, "", "unknown"},
		{"null row scope", "", `null`, "", "unknown"},
		{"malformed row scope", "", `{}`, "", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			storageEnvironment(t)
			results := runStorageProbe(t, func(req *http.Request) (*http.Response, error) {
				object := "file"
				if req.URL.Path == "/vector_stores" {
					object = "vector_store"
				}
				row := ""
				if tc.record != "" {
					row = `{"object":"` + object + `","id":"resource_a","project_id":` + tc.record + `}`
				}
				page := `{"object":"list",` + tc.envelope + `"data":[` + row + `],"has_more":false}`
				header := make(http.Header)
				if tc.header != "" {
					header.Set("OpenAI-Project", tc.header)
				}
				return &http.Response{StatusCode: http.StatusOK, Header: header, Body: io.NopCloser(strings.NewReader(page)), Request: req}, nil
			})
			for _, check := range results {
				if check.Status != tc.want || (tc.want == "unknown" && check.Reason != "invalid_page") {
					t.Fatalf("unexpected check: %+v", check)
				}
			}
		})
	}
}
