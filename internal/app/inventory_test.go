package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

func inventoryTestRoot(t *testing.T, writer io.Writer) *cli.Command {
	t.Helper()
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_ADMIN_KEY", "OPENAI_BASE_URL", "OPENAI_CUSTOM_HEADERS", "OPENAI_PROJECT_ID", "OPENAI_ORG_ID", "OPENAI_PROFILE", "OPENAI_MTLS_CLIENT_CERT_FILE", "OPENAI_MTLS_CLIENT_KEY_FILE"} {
		t.Setenv(name, "")
	}
	t.Setenv("OPENAI_API_KEY", "synthetic-api-credential")
	t.Setenv("OPENAI_ADMIN_KEY", "synthetic-admin-credential")
	root := &cli.Command{
		Name: "openai", Writer: writer, ErrWriter: io.Discard,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "base-url"},
			&cli.StringFlag{Name: "api-key"},
			&cli.StringFlag{Name: "admin-api-key"},
			&cli.StringFlag{Name: "organization"},
			&cli.StringFlag{Name: "project"},
			&cli.StringFlag{Name: "format", Value: "auto"},
			&cli.StringFlag{Name: "format-error", Value: "auto"},
			&cli.StringFlag{Name: "transform"},
			&cli.BoolFlag{Name: "raw-output"},
			&cli.BoolFlag{Name: "debug"},
			request.NewRequestHeaderFlag(),
		},
	}
	ConfigureCommand(root)
	return root
}

func TestInventoryMixedCredentialsAndScope(t *testing.T) {
	var out bytes.Buffer
	root := inventoryTestRoot(t, &out)
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.Method != "GET" || r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.ContentLength > 0 {
			t.Error("unexpected method, scope, or body")
		}
		wantAuth := "Bearer synthetic-api-credential"
		if strings.HasPrefix(r.URL.Path, "/v1/organization/") {
			wantAuth = "Bearer synthetic-admin-credential"
		}
		if r.Header.Get("Authorization") != wantAuth {
			t.Error("wrong credential class")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Unknown", "synthetic-header-secret")
		switch r.URL.Path {
		case "/v1/files":
			io.WriteString(w, `{"object":"list","data":[{"object":"file","id":"file_a","filename":"synthetic-content-secret","unknown":"synthetic-content-secret"}],"has_more":false}`)
		case "/v1/organization/projects/proj_synthetic/api_keys":
			if r.URL.Query().Get("owner_project_access") != "any" {
				t.Error("wrong key visibility")
			}
			io.WriteString(w, `{"object":"list","data":[{"object":"organization.project.api_key","id":"key_a","redacted_value":"synthetic-admin-credential"}],"has_more":false}`)
		default:
			t.Error("unreviewed route")
			http.Error(w, "synthetic-body-secret", 500)
		}
	}))
	defer server.Close()
	err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/", "inventory", "export", "--project-id", "proj_synthetic", "--family", "files", "--family", "api_keys"})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 {
		t.Fatalf("calls=%d", len(paths))
	}
	var result struct {
		Complete bool `json:"complete"`
		Families []struct {
			Name  string                       `json:"name"`
			Items []map[string]json.RawMessage `json:"items"`
		} `json:"families"`
	}
	if json.Unmarshal(out.Bytes(), &result) != nil || !result.Complete {
		t.Fatal("missing complete JSON report")
	}
	counts := map[string]int{}
	for _, family := range result.Families {
		if family.Name != "files" && family.Name != "api_keys" {
			continue
		}
		counts[family.Name] = len(family.Items)
		for _, item := range family.Items {
			for _, key := range []string{"filename", "unknown", "redacted_value"} {
				if _, ok := item[key]; ok {
					t.Fatalf("unexpected projected field %q", key)
				}
			}
		}
	}
	if counts["files"] != 1 || counts["api_keys"] != 1 {
		t.Fatalf("unexpected projected counts: %v", counts)
	}
	for _, token := range []string{"synthetic-header-secret", "synthetic-content-secret", "synthetic-admin-credential", "synthetic-api-credential"} {
		if strings.Contains(out.String(), token) {
			t.Fatal("sensitive data reached output")
		}
	}
}

func TestInventoryRejectsUnsafeConfigurationBeforeRequests(t *testing.T) {
	cases := [][]string{
		{"inventory", "export"},
		{"--project", "proj_other", "inventory", "export", "--project-id", "proj_synthetic"},
		{"--project", "proj_synthetic", "--header", "OpenAI-Project: proj_other", "inventory", "export", "--project-id", "proj_synthetic"},
		{"--header", "Authorization: Bearer synthetic-secret", "inventory", "export", "--project-id", "proj_synthetic"},
		{"--debug", "inventory", "export", "--project-id", "proj_synthetic"},
		{"--debug", "--debug-body", "inventory", "export", "--project-id", "proj_synthetic"},
		{"--transform", "data", "inventory", "export", "--project-id", "proj_synthetic"},
		{"inventory", "export", "--project-id", "proj_synthetic", "--family", "unknown"},
	}
	for i, args := range cases {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			var out bytes.Buffer
			root := inventoryTestRoot(t, &out)
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; http.Error(w, "unexpected", 500) }))
			defer server.Close()
			argv := append([]string{"openai", "--profile", "", "--base-url", server.URL}, args...)
			if root.Run(t.Context(), argv) == nil {
				t.Fatal("unsafe configuration accepted")
			}
			if calls != 0 {
				t.Fatal("request sent before validation")
			}
		})
	}
}

type inventoryShortWriter struct{}

func (inventoryShortWriter) Write(p []byte) (int, error) { return len(p) / 2, nil }

func TestInventoryShortWriteIsFailure(t *testing.T) {
	root := inventoryTestRoot(t, inventoryShortWriter{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
	}))
	defer server.Close()
	err := root.Run(context.Background(), []string{"openai", "--profile", "", "--base-url", server.URL, "inventory", "export", "--project-id", "proj_synthetic", "--family", "files"})
	if err == nil {
		t.Fatal("short output write reported success")
	}
}
