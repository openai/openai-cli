package projectconfig

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

type policy func(*cli.Command) []option.RequestOption
type api struct {
	target           binding
	project, admin   openai.Client
	apiKey, adminKey bool
	secrets          []string
}

var errTarget = errors.New("Match the configured organization, project and API endpoint to the reviewed target.")
var errResponse = errors.New("invalid_response")
var errArchived = errors.New("archived_project")

func newAPI(cmd *cli.Command, m *manifest, defaults policy, secrets []string) (*api, error) {
	root := cmd.Root()
	resolution, ok := request.ConfiguredProjectContext(root)
	if !ok || resolution.Organization.Value != m.Organization || resolution.Project.Value != m.Project {
		return nil, errTarget
	}
	endpoint := root.String("base-url")
	if endpoint == "" {
		endpoint = os.Getenv("OPENAI_BASE_URL")
	}
	if endpoint == "" {
		endpoint = "https://api.openai.com/v1/"
	}
	u, err := url.Parse(endpoint)
	if err != nil || request.ValidateBaseURL(endpoint, "API endpoint") != nil || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.RawPath != "" || secret([]byte(endpoint), secrets) {
		return nil, errTarget
	}
	endpoint = strings.TrimRight(endpoint, "/") + "/"
	opts := append(defaults(cmd), request.ConfirmedMutationOptions(cmd, false)...)
	a := &api{target: binding{m.Workspace, endpoint, m.Organization, m.Project, m.source}, secrets: secrets, apiKey: root.String("api-key") != "", adminKey: root.String("admin-api-key") != ""}
	a.project = openai.NewClient(append(opts, option.WithAdminAPIKey(""))...)
	a.admin = openai.NewClient(append(opts, option.WithAPIKey(""))...)
	return a, nil
}

func (a *api) hasKey(kind string) bool {
	if kinds[kind].admin {
		return a.adminKey
	}
	return a.apiKey
}

type object = map[string]any

// Decode without folding keys or rounding numbers. A duplicated identity or
// field must never determine which object the approved operation modifies.
func readObject(r io.Reader) (object, error) {
	data, err := io.ReadAll(r)
	if err != nil || !utf8.Valid(data) || !json.Valid(data) {
		return nil, errResponse
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var next func() (any, error)
	next = func() (any, error) {
		value, err := d.Token()
		if err != nil {
			return nil, errResponse
		}
		switch value {
		case json.Delim('{'):
			o := object{}
			for d.More() {
				key, err := d.Token()
				k, ok := key.(string)
				if _, dup := o[k]; dup || !ok || err != nil {
					return nil, errResponse
				}
				o[k], err = next()
				if err != nil {
					return nil, err
				}
			}
			_, err = d.Token()
			return o, err
		case json.Delim('['):
			items := []any{}
			for d.More() {
				item, err := next()
				if err != nil {
					return nil, err
				}
				items = append(items, item)
			}
			_, err = d.Token()
			return items, err
		}
		return value, nil
	}
	v, err := next()
	result, ok := v.(object)
	if !ok || err != nil {
		return nil, errResponse
	}
	return result, nil
}

type apiError struct {
	status int
	reason string
	sent   bool
}

func (e *apiError) Error() string {
	if e.status == 0 {
		return e.reason
	}
	return fmt.Sprintf("%s (HTTP %d)", e.reason, e.status)
}

func (a *api) call(ctx context.Context, kind, method, route string, body object, files map[string][]byte) (object, error) {
	if !a.hasKey(kind) {
		return nil, &apiError{reason: "missing_credential"}
	}
	client := &a.project
	if kinds[kind].admin {
		client = &a.admin
	}
	var opts []option.RequestOption
	switch kind {
	case "agent", "environment-template", "vault":
		opts = append(opts, option.WithHeader("OpenAI-Beta", "agents=v1"))
	case "vector-store":
		opts = append(opts, option.WithHeader("OpenAI-Beta", "assistants=v2"))
	}
	if files != nil {
		data, contentType, err := skillUpload(files, strings.HasSuffix(route, "/versions"))
		if err != nil {
			return nil, &apiError{reason: "skill_upload_failed"}
		}
		opts = append(opts, option.WithRequestBody(contentType, data))
	} else if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return nil, &apiError{reason: "invalid_fields"}
		}
		opts = append(opts, option.WithRequestBody("application/json", data))
	}
	response, err := a.send(ctx, client, method, route, opts)
	if err != nil {
		return nil, err
	}
	defer response.Close()
	return readObject(response)
}

func (a *api) send(ctx context.Context, client *openai.Client, method, route string, opts []option.RequestOption) (io.ReadCloser, error) {
	var response *http.Response
	failure := &apiError{reason: "request_failed"}
	opts = append(opts, option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
		if req.URL.String() != a.target.Endpoint+route || req.Method != method || req.Header.Get("OpenAI-Project") != a.target.Project || req.Header.Get("OpenAI-Organization") != a.target.Organization {
			failure.reason = "target_mismatch"
			return nil, errTarget
		}
		failure.sent = true
		resp, err := next(req)
		if resp != nil {
			failure.status = resp.StatusCode
			if resp.StatusCode != 200 && resp.StatusCode != 201 && resp.Body != nil {
				_ = resp.Body.Close()
				resp.Body = http.NoBody
			}
		}
		return resp, err
	}))
	err := client.Execute(ctx, method, route, nil, &response, opts...)
	if err != nil || response == nil || response.Body == nil || failure.status != 200 && failure.status != 201 {
		if response != nil && response.Body != nil {
			_ = response.Body.Close()
		}
		switch failure.status {
		case 401, 403:
			failure.reason = "permission_denied"
		case 404:
			failure.reason = "not_found"
		case 405, 501:
			failure.reason = "unsupported_operation"
		case 409, 412:
			failure.reason = "conflict"
		case 429:
			failure.reason = "rate_limited"
		}
		if ctx.Err() != nil {
			failure.reason = "cancelled"
		}
		return nil, failure
	}
	return response.Body, nil
}

func routeFor(kind, project, id string) (string, error) {
	c, ok := kinds[kind]
	if !ok || id != "" && !token.MatchString(id) {
		return "", errState
	}
	if kind == "agent" && (id == "environments" || id == "sessions") {
		return "", errState
	}
	route := c.collection
	if kind == "project-user" {
		if !strings.HasPrefix(project, "proj_") || !token.MatchString(project) {
			return "", errTarget
		}
		route = "organization/projects/" + project + "/users"
	}
	if id != "" {
		route += "/" + id
	}
	return route, nil
}

// A reference must stay pinned when the service publishes a later version.
var pinnedVersion = regexp.MustCompile(`^[1-9][0-9]*$`)

func (a *api) validVersion(v string) bool {
	return pinnedVersion.MatchString(v) && !secret([]byte(v), a.secrets)
}

func (a *api) validID(id string) bool { return token.MatchString(id) && !secret([]byte(id), a.secrets) }

func (a *api) get(ctx context.Context, kind, project, id string) (object, error) {
	if !a.validID(id) {
		return nil, errResponse
	}
	path, err := routeFor(kind, project, id)
	if err != nil {
		return nil, err
	}
	got, err := a.call(ctx, kind, http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, err
	}
	if got["object"] != kinds[kind].object || got["id"] != id {
		return nil, errResponse
	}
	if kind == "project" {
		switch got["status"] {
		case "active":
		case "archived":
			return nil, errArchived
		default:
			return nil, errResponse
		}
	}
	if kind == "skill" {
		for _, field := range []string{"default_version", "latest_version"} {
			v, _ := got[field].(string)
			if !a.validVersion(v) {
				return nil, errors.New("unresolved_version")
			}
		}
	}
	return got, nil
}
