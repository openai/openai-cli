package cli_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/mocktest"
)

func TestProjectTextWatermarkingUpdateContract(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "openai")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	mocktest.CopyCLI(t, binary)
	for _, tc := range []struct {
		name, stdin, body string
		flags             []string
	}{
		{name: "restore inheritance", body: `{"source":"organization_default"}`, flags: []string{"--source", "organization_default"}},
		{name: "implicit override", body: `{"enabled_model_ids":["model-test"]}`, flags: []string{"--enabled-model-id", "model-test"}},
		{name: "omitted list is a no-op", body: `{}`},
		{name: "empty list disables watermarking", stdin: `{"enabled_model_ids":[]}`, body: `{"enabled_model_ids":[]}`},
		{name: "explicit empty override", stdin: `{"source":"project_override","enabled_model_ids":[]}`, body: `{"source":"project_override","enabled_model_ids":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var count atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				count.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/organization/projects/proj_test/text_watermarking" {
					t.Errorf("unexpected route: %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer synthetic-admin-key" {
					t.Error("request did not use admin authentication")
				}
				var got, want any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
					t.Errorf("decode request: %v", err)
				}
				if err := json.Unmarshal([]byte(tc.body), &want); err != nil {
					t.Errorf("invalid fixture: %v", err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("body = %#v, want %#v", got, want)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"organization.project.text_watermarking","source":"organization_default","enabled_model_ids":[]}`)
			}))
			defer server.Close()
			args := []string{"--base-url", server.URL, "--format", "raw", "admin:organization:projects:text-watermarking", "update", "--project-id", "proj_test"}
			command := exec.CommandContext(t.Context(), binary, append(args, tc.flags...)...)
			command.Env = []string{"FORCE_COLOR=0", "OPENAI_ADMIN_KEY=synthetic-admin-key", "OPENAI_API_KEY=synthetic-project-key"}
			command.Stdin = strings.NewReader(tc.stdin)
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("CLI: %v (%s)", err, output)
			}
			if got := count.Load(); got != 1 {
				t.Errorf("request count = %d, want 1", got)
			}
		})
	}
}
