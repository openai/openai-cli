package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/stretchr/testify/require"
)

func TestMainRequestPreviewMatchesDispatch(t *testing.T) {
	path := filepath.Join(t.TempDir(), "private-marker.yaml")
	document := "model: private-marker-model\nmessages:\n  - role: user\n    content: private-marker-text\ntemperature: 1\n"
	require.NoError(t, os.WriteFile(path, []byte(document), 0600))

	for _, tc := range []struct {
		name  string
		args  []string
		stdin string
	}{
		{
			name:  "flags override piped request",
			args:  []string{"responses", "create", "--request-file", "-", "--store=false", "--max-output-tokens", "42"},
			stdin: `{"model":"private-marker-model","input":"private-marker-text","metadata":{"private-marker-name":"private-marker-value"},"store":true,"temperature":null}`,
		},
		{
			name: "named chat request",
			args: []string{"chat", "completions", "create", "--request-file", path, "--temperature", "0"},
		},
		{
			name:  "token count with explicit stdin",
			args:  []string{"responses", "input-tokens", "count", "--model", "private-marker-model", "--input", "@-"},
			stdin: "https://example.invalid/?token=private-marker-token",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{}`)
			args := append([]string{"--header", "X-Private: private-marker-value"}, tc.args...)
			preview := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.stdin)),
				[]string{"OPENAI_API_KEY=private-marker-key"}, append(args, "--dry-run")...)
			require.Empty(t, requests)
			require.Zero(t, preview.code, preview.stderr)
			require.Empty(t, preview.stderr)
			require.NotContains(t, preview.stdout, "private-marker")
			require.NotContains(t, preview.stdout, server.URL)
			var plan struct {
				DryRun bool `json:"dry_run"`
				Method string
				Path   string
				Body   map[string]any
			}
			require.NoError(t, json.Unmarshal([]byte(preview.stdout), &plan))
			require.True(t, plan.DryRun)

			// Compare against the actual SDK request, independently of the preview encoder.
			sent := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.stdin)), nil, args...)
			require.Zero(t, sent.code, sent.stderr)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, req.method, plan.Method)
			require.Equal(t, req.path, plan.Path)
			var body map[string]any
			require.NoError(t, json.Unmarshal(req.body, &body))
			require.Len(t, plan.Body, len(body))
			for key, value := range body {
				require.Contains(t, plan.Body, key)
				switch value.(type) {
				case bool, float64, nil:
					require.Equal(t, value, plan.Body[key], key)
				default:
					require.NotEqual(t, value, plan.Body[key], key)
				}
			}
		})
	}
}

func TestMainRequestPreviewWithoutCredentials(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	env := adminCredentialsProxyEnv(server.URL, []string{
		"OPENAI_CLI_TEST_RESPONSES_SERVER=" + server.URL, "OPENAI_BASE_URL=https://api.openai.com/v1",
		"OPENAI_UNTRUSTED_STDIN=true",
	})
	// Untrusted input must never open the missing file, even for a local preview.
	stdin := shellFileInput(t, []byte(`{"input":"@private-marker-missing","private-marker-name":123456789,"stream":true}`))
	got := runMainDispatchWithStdin(t, "bash", env, stdin, "openai", "responses", "create", "--dry-run")
	require.Empty(t, requests)
	require.Zero(t, got.code, got.stderr)
	require.Empty(t, got.stderr)
	require.NotContains(t, got.stdout, "private-marker")
	require.NotContains(t, got.stdout, "123456789")
	var plan struct {
		Body           map[string]any
		RedactedFields int `json:"additional_redacted_fields"`
	}
	require.NoError(t, json.Unmarshal([]byte(got.stdout), &plan))
	require.Equal(t, modeldefaults.Responses, plan.Body["model"])
	require.Equal(t, true, plan.Body["stream"])
	require.Equal(t, 1, plan.RedactedFields)
}

func TestMainRequestPreviewRejectsInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		stdin string
	}{
		{[]string{"responses", "create", "--request-file", "-"}, "private-marker: [}"},
		{[]string{"responses", "create", "--input", "@-", "--request-file", "-"}, `{"model":"private-marker"}`},
		{[]string{"responses", "create", "--input", "@" + filepath.Join(t.TempDir(), "private-marker")}, ""},
		{[]string{"chat", "completions", "create", "--model", "private-marker"}, ""},
	} {
		server, requests := globalFlagsServer(t, `{}`)
		got := runShellFileCommand(t, server, shellFileInput(t, []byte(tc.stdin)), nil, append(tc.args, "--dry-run")...)
		require.Empty(t, requests)
		require.NotZero(t, got.code, tc.args)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, "private-marker")
		var diagnostic struct{ Message string }
		require.NoError(t, json.Unmarshal([]byte(got.stderr), &diagnostic))
		require.NotEmpty(t, diagnostic.Message)
	}
}

func TestMainRequestPreviewNeverFallsThrough(t *testing.T) {
	for _, args := range [][]string{
		{"responses", "create", "--input", "--dry-run"},
		{"responses", "create", "--input", "hello", "--dry-run=false"},
		{"responses", "create", "--input", "hello", "--dry-run", "--dry-run"},
		{"responses", "create", "--input", "hello", "--dry-run", "--answer-only"},
		{"chat:completions", "create", "--message", `{"role":"user","content":"hello"}`, "--model", "--dry-run"},
		{"responses:input-tokens", "count", "--input", "hello", "--model", "--dry-run"},
	} {
		server, requests := globalFlagsServer(t, `{}`)
		got := runShellFileCommand(t, server, shellFileInput(t, nil), nil, args...)
		require.Empty(t, requests, args)
		require.NotZero(t, got.code, args)
		require.Empty(t, got.stdout, args)
		require.Contains(t, got.stderr, "dry-run", args)
	}

	server, requests := globalFlagsServer(t, `{}`)
	got := runShellFileCommand(t, server, shellFileInput(t, nil), nil, "responses", "create", "--input=--dry-run")
	require.Zero(t, got.code, got.stderr)
	var body map[string]any
	require.NoError(t, json.Unmarshal(globalFlagsOneRequest(t, requests).body, &body))
	require.Equal(t, "--dry-run", body["input"])
}

func TestMainRequestPreviewRedactsDebugAndLargeInput(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	doc := `{"input":[{"role":"user","content":"` + strings.Repeat("private-marker", 1<<20) +
		`"}],"metadata":{"private-marker":"abc"},"temperature":"private-marker","private-marker":1234567}`
	got := runShellFileCommand(t, server, shellFileInput(t, []byte(doc)), nil,
		"--debug", "--debug-body", "responses", "create", "--request-file", "-", "--dry-run")
	require.Empty(t, requests)
	require.Zero(t, got.code, got.stderr)
	require.Empty(t, got.stderr)
	require.NotContains(t, got.stdout, "private-marker")
	require.NotContains(t, got.stdout, "1234567")
	require.Contains(t, got.stdout, `"input":"[redacted array]"`)
	require.Contains(t, got.stdout, `"metadata":"[redacted object]"`)
	require.Contains(t, got.stdout, `"temperature":"[redacted]"`)
	require.Contains(t, got.stdout, `"additional_redacted_fields":1`)
}

func TestMainRequestPreviewHelp(t *testing.T) {
	server, requests := globalFlagsServer(t, `{}`)
	for _, args := range [][]string{{"responses", "create"}, {"chat", "completions", "create"}, {"responses", "input-tokens", "count"}} {
		for _, invocation := range [][]string{append(args, "--help"), append([]string{"help", "--all"}, args...)} {
			got := runShellFileCommand(t, server, shellFileInput(t, nil), nil, invocation...)
			require.Zero(t, got.code, got.stderr)
			require.Contains(t, got.stdout, "--dry-run")
			require.Contains(t, got.stdout, "redacted")
		}
	}
	require.Empty(t, requests)
}

func TestMainAmbiguousRequestOptionsStayOffline(t *testing.T) {
	server, requests := localUtilitiesRequestTrap(t)
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-key", "OPENAI_ADMIN_KEY=synthetic-admin"}
	for _, command := range []string{
		"files delete --file-id file_1 --transform",
		"admin org projects create Example --transform",
		"admin org projects create --name",
		"responses create --input",
		"images generate --prompt",
		"chat:completions create --model",
	} {
		for _, option := range []string{"--help", "-h", "--h", "-help=true", "--dry-run", "-dry-run=1", "--version", "-v"} {
			t.Run(command+"/"+option, func(t *testing.T) {
				args := append(strings.Fields("openai "+command), option)
				got := runMainDispatchWithEnv(t, "bash", env, args...)
				require.Zero(t, requests.Load())
				require.NotZero(t, got.code)
				if command == "responses create --input" {
					require.Equal(t, 1, got.code)
				}
				require.Empty(t, got.stdout)
				require.NotContains(t, got.stderr, "synthetic-")
				require.Contains(t, got.stderr, "--option=")
			})
		}
	}
	for _, command := range []string{
		"--organization --dry-run files delete --file-id file_1",
		"--organization --help files delete --file-id file_1",
		"--transform --version files delete file_1",
		"--project --version=false files delete file_1",
		"files --organization -version delete file_1",
		"files delete file_1 --transform --v",
		"responses create --input -- --transform -v",
		"skills download skill_demo --transform --version --version 2",
		"skills:versions delete --skill-id skill_demo --version -v",
		"admin org projects create Example --transform --dry-run --dry-run=false",
		"responses create --input -- --transform --help",
		"responses create --input -- --transform --dry-run",
	} {
		got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command)...)
		require.Zero(t, requests.Load(), command)
		require.NotZero(t, got.code, command)
	}
}

func TestMainAmbiguousRequestOptionsPreserveProfiles(t *testing.T) {
	home := t.TempDir()
	env := profileProcessEnvironment(home)
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "profile", "create", "demo")
	require.Zero(t, got.code, got.stderr)
	path := profileRegistryPath(t, home)
	before, err := os.ReadFile(path)
	require.NoError(t, err)
	for _, command := range []string{
		"--organization --help profile create another",
		"profile set demo --project --dry-run",
		"--organization -h profile delete demo",
		"--organization --version profile delete demo",
	} {
		got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command)...)
		require.NotZero(t, got.code, command)
		after, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, before, after)
	}
}

func TestMainRequestOptionsAfterDelimiterStayLiteral(t *testing.T) {
	for _, value := range []string{"--dry-run", "--help", "-h", "--version", "-v"} {
		server, requests := globalFlagsServer(t, `{"id":"model_test","object":"model"}`)
		got := runShellFileCommand(t, server, shellFileInput(t, nil), nil, "models", "retrieve", "--", value)
		require.Zero(t, got.code, got.stderr)
		require.NotEmpty(t, globalFlagsOneRequest(t, requests))
	}
}

func TestMainRequestOptionsAfterImplicitParserStopStayOffline(t *testing.T) {
	for _, route := range []string{"admin projects users delete", "projects users delete", "admin:organization:projects:users delete"} {
		for _, operands := range []string{"-1", "-?", "--organization -- -1", "-1 --"} {
			for _, option := range []string{"--dry-run", "--help"} {
				command := route + " " + operands + " " + option
				t.Run(command, func(t *testing.T) {
					server, requests := localUtilitiesRequestTrap(t)
					env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=synthetic-admin"}
					got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command)...)
					require.Zero(t, requests.Load())
					require.Empty(t, got.stdout)
					require.Contains(t, got.stderr, "--option=")
					if option == "--dry-run" {
						require.Equal(t, 3, got.code)
					} else {
						require.Equal(t, 1, got.code)
					}
				})
			}
		}
	}
}

func TestMainRequestOptionsAfterExplicitParserStopStayLiteral(t *testing.T) {
	for _, operands := range []string{"-- -1", "--organization -- -- proj_demo", "proj_demo --format=json --", "proj_demo --quiet --"} {
		for _, value := range []string{"--dry-run", "--help"} {
			command := "projects users delete " + operands + " " + value
			t.Run(command, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{"id":"example","object":"organization.project.user.deleted","deleted":true}`)
				env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=synthetic-admin"}
				got := runMainDispatchWithEnv(t, "bash", env, strings.Fields("openai "+command)...)
				require.Zero(t, got.code, got.stderr)
				req := globalFlagsOneRequest(t, requests)
				require.Equal(t, "DELETE", req.method)
				require.True(t, strings.HasSuffix(req.path, "/users/"+value), req.path)
			})
		}
	}
}
