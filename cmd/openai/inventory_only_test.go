package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/internal/autocomplete"
)

func TestInventoryOnlySelection(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i := calls.Add(1)
		want := []string{"/files", "/vector_stores"}[(i-1)%2]
		if r.Method != "GET" || r.URL.Path != want {
			t.Errorf("request %d: %s %s, want GET %s", i, r.Method, r.URL.Path, want)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
	}))
	defer server.Close()
	env := inventoryScopeEnv(server)
	var first string
	for _, flags := range [][]string{
		{"--only", "files,vector-stores"},
		{"--only=vector-stores", "--only", "files"},
		{"--only", "files, vector-stores", "--only=files"},
	} {
		calls.Store(0)
		args := append([]string{"openai", "inventory", "export", "--project-id", "proj_scope"}, flags...)
		result := runMainDispatchWithEnv(t, "bash", env, args...)
		var report struct {
			Filters  []string `json:"families_requested"`
			Complete bool     `json:"complete"`
		}
		if result.code != 0 || result.stderr != "" || calls.Load() != 2 || json.Unmarshal([]byte(result.stdout), &report) != nil ||
			!report.Complete || !slices.Equal(report.Filters, []string{"files", "vector_stores"}) {
			t.Fatalf("selection %q: exit=%d calls=%d filters=%v", flags, result.code, calls.Load(), report.Filters)
		}
		if first != "" && first != result.stdout {
			t.Fatal("equivalent selectors changed JSON")
		}
		first = result.stdout
	}
	calls.Store(0)
	for _, flags := range [][]string{
		{"--only="}, {"--only", " "}, {"--only", ",files"}, {"--only", "files,"}, {"--only", "files,,users"},
		{"--only", "files,unknown"}, {"--only", "files", "--only", "unknown"}, {"--only", "files", "--only="}, {"--only", "vector_stores"},
	} {
		args := append([]string{"openai", "inventory", "--project-id", "proj_scope"}, flags...)
		got := runMainDispatchWithEnv(t, "bash", env, args...)
		if got.code == 0 || got.stdout != "" || calls.Load() != 0 || !strings.Contains(got.stderr, "--only") {
			t.Fatalf("invalid selection %q: exit=%d calls=%d", flags, got.code, calls.Load())
		}
	}
}

func TestInventoryOnlyCompletion(t *testing.T) {
	env := []string{"OPENAI_CLI_COMPLETION_STATIC_VALUES=1", "OPENAI_CLI_COMPLETION_SCHEMA_VALUES=1", "OPENAI_BASE_URL=invalid-completion-url"}
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		for _, tc := range []struct {
			args []string
			want string
		}{
			{[]string{"inventory", "--only", "fi"}, "files"},
			{[]string{"inventory", "export", "--only", "files,vec"}, "files,vector-stores\nfiles,vector-store-files"},
			{[]string{"inventory", "--only=files,api"}, "--only=files,api-keys"},
			{[]string{"inventory", "export", "--only", "files", "--only", "service"}, "service-accounts"},
			{[]string{"inventory", "--only", "files,fi"}, ""},
			{[]string{"inventory", "--only", "unknown,api"}, ""},
			{[]string{"inventory", "--only", "files,\nusers,api"}, ""},
		} {
			got := runMainDispatchWithEnv(t, style, env, mainCompletionArgs(style, tc.args...)...)
			wantCode := int(autocomplete.ShellCompletionBehaviorSchemaValue)
			if tc.want == "" {
				wantCode = int(autocomplete.ShellCompletionBehaviorNoComplete)
			}
			if got.code != wantCode || got.stderr != "" || strings.TrimSuffix(got.stdout, "\n") != tc.want {
				t.Errorf("%s %q: %+v", style, tc.args, got)
			}
		}
	}
}
