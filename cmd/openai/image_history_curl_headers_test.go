package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageHistoryCurlReadsAccountHeadersAtReplay(t *testing.T) {
	sh, err := exec.LookPath("dash")
	if err != nil {
		sh, err = exec.LookPath("sh")
		if err != nil {
			t.Skip("curl recipes require a POSIX shell")
		}
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is unavailable")
	}
	type request struct {
		headers http.Header
		prompt  string
	}
	requests := make(chan request, 1)
	png := imageGenerationPNG(t)
	response := imageGenerationResponse(png)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var fields struct{ Prompt string }
		if strings.HasSuffix(r.URL.Path, "/edits") {
			fields.Prompt = r.FormValue("prompt")
		} else if err := json.NewDecoder(r.Body).Decode(&fields); err != nil {
			http.Error(w, "Invalid JSON", http.StatusBadRequest)
			return
		}
		requests <- request{r.Header.Clone(), fields.Prompt}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, response)
	}))
	defer server.Close()

	home := t.TempDir()
	env := append(imageGenerationEnv(server, home), "OPENAI_PROJECT_ID=project-at-export", "OPENAI_ORG_ID=organization-at-export")
	run := func(args ...string) mainDispatchResult {
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	prompt := "A copper 'pot'\n雪\twith detail\u2066\u0085\n"
	saved := run("images", "generate", "--prompt", prompt)
	require.Zero(t, saved.code, saved.stderr)
	require.Equal(t, prompt, (<-requests).prompt)
	recipe := run("images", "history", "recipe", "latest", "--language", "curl")
	require.Zero(t, recipe.code, recipe.stderr)
	require.NotContains(t, recipe.stdout, "project-at-export")
	require.NotContains(t, recipe.stdout, "organization-at-export")
	require.NotContains(t, recipe.stdout, "\u2066")
	require.NotContains(t, recipe.stdout, "\u0085")

	replay := func(t *testing.T, shell, script string, accountEnv ...string) request {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), shell, "-eu", "-c", script)
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "OPENAI_API_KEY=synthetic", "OPENAI_BASE_URL=" + server.URL}, accountEnv...)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return <-requests
	}
	for _, tc := range []struct {
		name, project, organization string
		setProject, setOrganization bool
	}{
		{name: "unset"},
		{name: "empty", setProject: true, setOrganization: true},
		{name: "project only", project: "project-123", setProject: true},
		{name: "organization only", organization: "org-123", setOrganization: true},
		{name: "both", project: `project $name; "sales"`, organization: `org 'a' \ b`, setProject: true, setOrganization: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var accountEnv []string
			if tc.setProject {
				accountEnv = append(accountEnv, "OPENAI_PROJECT_ID="+tc.project)
			}
			if tc.setOrganization {
				accountEnv = append(accountEnv, "OPENAI_ORG_ID="+tc.organization)
			}
			got := replay(t, sh, recipe.stdout, accountEnv...)
			require.Equal(t, prompt, got.prompt)
			for key, want := range map[string]string{"OpenAI-Project": tc.project, "OpenAI-Organization": tc.organization} {
				if want == "" {
					require.Empty(t, got.headers.Values(key), key)
				} else {
					require.Equal(t, []string{want}, got.headers.Values(key), key)
				}
			}
		})
	}
	t.Run("multipart", func(t *testing.T) {
		source := filepath.Join(home, "source image.png")
		require.NoError(t, os.WriteFile(source, png, 0600))
		edit := run("images", "edit", "--image", source, "--prompt", prompt)
		require.Zero(t, edit.code, edit.stderr)
		require.Equal(t, prompt, (<-requests).prompt)
		recipe := run("images", "history", "recipe", "latest", "--language", "curl")
		require.Zero(t, recipe.code, recipe.stderr)
		for _, shell := range []string{"sh", "dash", "bash", "zsh"} {
			t.Run(shell, func(t *testing.T) {
				path, err := exec.LookPath(shell)
				if err != nil {
					t.Skip(shell + " is unavailable")
				}
				got := replay(t, path, recipe.stdout, "OPENAI_PROJECT_ID=project-edit", "OPENAI_ORG_ID=org-edit")
				require.Equal(t, prompt, got.prompt)
				require.Equal(t, "project-edit", got.headers.Get("OpenAI-Project"))
				require.Equal(t, "org-edit", got.headers.Get("OpenAI-Organization"))
			})
		}

		edit = runImageGeneration(t, server, home, `{"prompt":"before\u0000after"}`, "--project", "project-at-export", "--organization", "organization-at-export", "images", "edit", "--image", source)
		require.Zero(t, edit.code, edit.stderr)
		require.Equal(t, "before\x00after", (<-requests).prompt)
		invalid := run("images", "history", "recipe", "latest", "--language", "curl")
		require.NotZero(t, invalid.code)
		require.Empty(t, invalid.stdout)
		require.Contains(t, invalid.stderr, "Use the Python or Node.js recipe")
	})
}
