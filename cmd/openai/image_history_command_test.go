package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainProfileHistoryIsolationAndSetupPreview(t *testing.T) {
	png := imageGenerationPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/images/generations", r.URL.Path)
		require.Equal(t, "proj_one", r.Header.Get("OpenAI-Project"))
		require.Equal(t, "org_one", r.Header.Get("OpenAI-Organization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	home := t.TempDir()
	// A developer or CI runner can have a configuration directory outside HOME.
	outerConfig := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", outerConfig)
	t.Setenv("APPDATA", outerConfig)
	run := func(args ...string) mainDispatchResult {
		t.Helper()
		got := runImageGeneration(t, server, home, "", args...)
		require.Zero(t, got.code, got.stderr)
		return got
	}
	for _, name := range []string{"one", "two"} {
		run("profile", "create", name)
		run("profile", "set", name, "--project=proj_"+name, "--organization=org_"+name)
	}
	run("profile", "activate", "two")
	require.NoDirExists(t, filepath.Join(outerConfig, "openai"))
	run("--profile=one", "images", "generate", "--prompt", "Partitioned synthetic image")
	require.NotEmpty(t, run("--profile=one", "images", "history", "path", "latest").stdout)
	require.JSONEq(t, "[]", run("images", "history", "--format=json").stdout)
	run("images", "history", "clear", "--yes")
	require.NotEmpty(t, run("--profile=one", "images", "history", "path", "latest").stdout)
	for _, name := range []string{"one", "two"} {
		preview := run("--profile="+name, "projects", "setup", "--name", "Demo", "--email", "alex@example.test", "--format=json", "--dry-run")
		require.Contains(t, preview.stdout, "Organization: org_"+name)
	}
}

func TestMainImageHistoryLatestUsesCurrentProject(t *testing.T) {
	png := imageGenerationPNG(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	home := t.TempDir()
	run := func(project string, args ...string) mainDispatchResult {
		return runImageGeneration(t, server, home, "", append([]string{"--project", project}, args...)...)
	}
	for _, item := range []struct{ project, prompt string }{
		{"one", "First result"}, {"one", "Second result"}, {"two", "Another project"},
	} {
		got := run(item.project, "images", "generate", "--prompt", item.prompt)
		require.Zero(t, got.code, got.stderr)
	}
	for _, project := range []string{"one", "two"} {
		var rows []struct {
			ID    string
			Files []struct{ Path string }
		}
		list := run(project, "--format", "json", "images", "history")
		require.Zero(t, list.code, list.stderr)
		require.NoError(t, json.Unmarshal([]byte(list.stdout), &rows))
		require.NotEmpty(t, rows)
		require.Len(t, rows[0].ID, 32)
		require.Len(t, rows[0].Files, 1)
		for _, selector := range []string{"latest", rows[0].ID} {
			path := run(project, "images", "history", "path", selector)
			require.Zero(t, path.code, path.stderr)
			require.Equal(t, rows[0].Files[0].Path+"\n", path.stdout)
		}
		text := run(project, "images", "history")
		require.Zero(t, text.code, text.stderr)
		require.True(t, strings.HasPrefix(text.stdout, rows[0].ID+"  "))
		require.NotContains(t, text.stdout, "path latest")
	}
	empty := run("empty", "images", "history", "path", "latest")
	require.NotZero(t, empty.code)
	require.Contains(t, empty.stderr, "No saved image history for this project")
}

func TestMainImageHistoryRecipeRequiresReusableEditInputs(t *testing.T) {
	source, payload := imageUploadSource(t)
	for _, tc := range []struct {
		name, image, guide, stdin string
		explicitGuide             bool
	}{
		{"piped mask", source, "mask", "", false}, {"piped markup", source, "markup", "", false},
		{"stdin image", "/dev/stdin", "", string(payload), false}, {"fd image", "/dev/fd/0", "", string(payload), false},
		{"local mask", source, "mask", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.Contains(t, r.Header.Get("Content-Type"), "multipart/form-data")
				require.True(t, bytes.Contains(body, payload), "image bytes missing on wire")
				if tc.guide != "" {
					require.Contains(t, string(body), `name="`+tc.guide+`"`)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, imageGenerationResponse(payload))
			}))
			defer server.Close()
			home := t.TempDir()
			input := tc.stdin
			args := []string{"images", "edit", "--image", tc.image, "--prompt", "Test attachment"}
			if tc.explicitGuide {
				args = append(args, "--"+tc.guide, source)
			} else if tc.guide != "" {
				encoded, err := json.Marshal(map[string]string{tc.guide: source})
				require.NoError(t, err)
				input = string(encoded)
			}
			edit := runImageGeneration(t, server, home, input, args...)
			require.Zero(t, edit.code, edit.stderr)
			record := runImageGeneration(t, server, home, "", "images", "history", "show", "latest")
			require.Zero(t, record.code, record.stderr)
			var saved struct {
				Incomplete bool `json:"incomplete_recipe"`
				Request    map[string]json.RawMessage
			}
			require.NoError(t, json.Unmarshal([]byte(record.stdout), &saved))
			recipe := runImageGeneration(t, server, home, "", "images", "history", "recipe", "latest", "--language", "curl")
			if tc.explicitGuide {
				require.False(t, saved.Incomplete)
				require.Contains(t, saved.Request, tc.guide)
				require.Zero(t, recipe.code, recipe.stderr)
				require.Contains(t, recipe.stdout, "mask=@")
				return
			}
			require.True(t, saved.Incomplete)
			if tc.guide != "" {
				require.NotContains(t, saved.Request, tc.guide)
			} else {
				require.NotContains(t, saved.Request, "image")
			}
			require.NotZero(t, recipe.code)
			require.Empty(t, recipe.stdout)
			require.Contains(t, recipe.stderr, "Some inputs were private or supplied on stdin")
		})
	}
}

func TestMainImageHistoryExplicitlyClearedProject(t *testing.T) {
	png := imageGenerationPNG(t)
	requestProjects := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestProjects <- r.Header.Get("OpenAI-Project")
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(png))
	}))
	defer server.Close()
	env := append(imageGenerationEnv(server, t.TempDir()), "OPENAI_PROJECT_ID=fixture-project")
	run := func(args ...string) mainDispatchResult {
		return runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
	}
	for _, tc := range []struct {
		args            []string
		prompt, project string
	}{
		{nil, "Project result", "fixture-project"}, {[]string{"--project="}, "Default result", ""},
	} {
		got := run(append(tc.args, "images", "generate", "--prompt", tc.prompt)...)
		require.Zero(t, got.code, got.stderr)
		require.Equal(t, tc.project, <-requestProjects)
	}
	for _, tc := range []struct {
		args   []string
		wanted string
	}{
		{nil, "Project result"}, {[]string{"--project="}, "Default result"},
	} {
		got := run(append(tc.args, "--format", "json", "images", "history")...)
		require.Zero(t, got.code, got.stderr)
		var rows []struct{ Request struct{ Prompt string } }
		require.NoError(t, json.Unmarshal([]byte(got.stdout), &rows))
		require.Len(t, rows, 1)
		require.Equal(t, tc.wanted, rows[0].Request.Prompt)
	}
	rotated := run("--project=", "--api-key=sk-other-fixture", "--format", "json", "images", "history")
	require.Zero(t, rotated.code, rotated.stderr)
	require.JSONEq(t, "[]", rotated.stdout)
	cleared := run("--project=", "images", "history", "clear", "--yes")
	require.Zero(t, cleared.code, cleared.stderr)
	original := run("images", "history", "show", "latest")
	require.Zero(t, original.code, original.stderr)
	require.Contains(t, original.stdout, "Project result")
}

func TestMainImageHistoryVariationRecipe(t *testing.T) {
	source, payload := imageUploadSource(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upload := readImageUpload(t, r)
		require.Equal(t, "/images/variations", upload.path)
		require.Equal(t, [][]byte{payload}, upload.files["image"])
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, imageGenerationResponse(payload))
	}))
	defer server.Close()

	for _, tc := range []struct{ name, path, stdin string }{
		{"local file", source, ""},
		{"stdin", "-", string(payload)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			result := runImageGeneration(t, server, home, tc.stdin, imageUploadArgs("create-variation", tc.path)...)
			require.Zero(t, result.code, result.stderr)
			recipe := runImageGeneration(t, server, home, "", "images", "history", "recipe", "latest")
			if tc.stdin != "" {
				require.NotZero(t, recipe.code)
				require.Empty(t, recipe.stdout)
				require.Contains(t, recipe.stderr, "Some inputs were private or supplied on stdin")
				return
			}
			require.Zero(t, recipe.code, recipe.stderr)
			var settings struct{ Image []string }
			require.NoError(t, json.Unmarshal([]byte(recipe.stdout), &settings))
			require.Equal(t, []string{source}, settings.Image)
		})
	}
}
