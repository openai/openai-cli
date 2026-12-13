package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/openai/openai-cli/internal/modeldefaults"
	"github.com/stretchr/testify/require"
)

func TestMainSkillsUseRequest(t *testing.T) {
	const notes = "Maya will send the agenda.\n"
	path := filepath.Join(t.TempDir(), "meeting notes.txt")
	require.NoError(t, os.WriteFile(path, []byte(notes), 0600))
	untrusted, err := json.Marshal(map[string]string{"input": "@" + path})
	require.NoError(t, err)

	for _, tc := range []struct {
		name, version, stdin, want string
		flags                      []string
	}{
		{"default", "", "", notes, []string{"--input", notes}},
		{"pinned file", "2", "", notes, []string{"--input", "@" + path}},
		{"latest from pipe", "latest", `{"input":"Summarize this"}`, "Summarize this", nil},
		{"explicit stdin stays text", "2", `{"input":"literal"}`, `{"input":"literal"}`, []string{"--input", "@-"}},
		{"untrusted pipe stays literal", "", string(untrusted), "@" + path, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, answerOnlyResponse)
			args := []string{"skills", "use", "--skill-id", "skill_demo", "--model", "fake-model", "--project", "proj-synthetic"}
			ref := map[string]any{"type": "skill_reference", "skill_id": "skill_demo"}
			if tc.version != "" {
				args = append(args, "--version", tc.version)
				ref["version"] = tc.version
			}
			var stdin *os.File
			if tc.stdin != "" {
				stdin = shellFileInput(t, []byte(tc.stdin))
			}
			got := runShellFileCommand(t, server, stdin, []string{"OPENAI_UNTRUSTED_STDIN=true"}, append(args, tc.flags...)...)
			require.Zero(t, got.code, got.stderr)
			require.Empty(t, got.stderr)
			require.JSONEq(t, answerOnlyResponse, got.stdout)
			req := globalFlagsOneRequest(t, requests)
			require.Equal(t, http.MethodPost, req.method)
			require.Equal(t, "/responses", req.path)
			require.Equal(t, "proj-synthetic", req.header.Get("OpenAI-Project"))
			var body map[string]any
			require.NoError(t, json.Unmarshal(req.body, &body))
			require.Equal(t, map[string]any{
				"model": "fake-model", "input": tc.want,
				"instructions": "Use the attached skill for this task. Read its SKILL.md in Hosted Shell first. If you cannot use it, say so.",
				"tools": []any{map[string]any{
					"type": "shell", "environment": map[string]any{"type": "container_auto", "skills": []any{ref}},
				}},
			}, body)
		})
	}
}

func TestMainSkillsUseDefaultModel(t *testing.T) {
	server, requests := globalFlagsServer(t, answerOnlyResponse)
	// Keep OpenAI host selection while the test transport sends all requests to loopback.
	got := runShellFileCommand(t, server, nil, []string{"OPENAI_CLI_TEST_RESPONSES_SERVER=" + server.URL},
		"--base-url", "https://api.openai.com/v1", "skills", "use", "--skill-id", "skill_demo", "--input", "Summarize this")
	require.Zero(t, got.code, got.stderr)
	req := globalFlagsOneRequest(t, requests)
	require.Equal(t, "/v1/responses", req.path)
	var body map[string]any
	require.NoError(t, json.Unmarshal(req.body, &body))
	require.Equal(t, modeldefaults.Responses, body["model"])
}

func TestMainSkillsUseStreamAnswer(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.Path != "/responses" ||
			json.NewDecoder(r.Body).Decode(&body) != nil || body["stream"] != true || body["tools"] == nil {
			t.Error("unexpected streaming skill request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		writeStreamingTextEvent(w, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hello"}`)
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		writeStreamingTextEvent(w, `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"!"}`)
		writeStreamingTextEvent(w, `{"type":"response.completed","response":`+answerOnlyResponse+`}`)
	}))
	t.Cleanup(server.Close)
	child, output, stderr, ctx := startStreamingTextCommand(t, server, "skills", "use",
		"--skill-id", "skill_demo", "--model", "fake-model", "--input", "Summarize this", "--stream=true", "--answer-only")
	readStreamingTextPrefix(t, ctx, output, "Hello")
	close(release)
	rest, err := io.ReadAll(output)
	require.NoError(t, err)
	require.NoError(t, child.Wait(), stderr.String())
	require.Equal(t, "!\n\nNext paragraph.\n", string(rest))
	require.Empty(t, stderr.String())
}

func TestMainSkillsUseRejectsInvalidInputBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name, stdin string
		args        []string
	}{
		{"bare without terminal", "", nil},
		{"missing ID", "", []string{"--input", "private-fixture"}},
		{"missing input", "", []string{"--skill-id", "skill_demo", "--model", "fake-model"}},
		{"blank input", "", []string{"--skill-id", "skill_demo", "--input", "  "}},
		{"invalid version", "", []string{"--skill-id", "skill_demo", "--version", "0", "--input", "private-fixture"}},
		{"piped tools", `{"input":"private-fixture","tools":[{"type":"web_search"}]}`, []string{"--skill-id", "skill_demo"}},
		{"conflicting format", "", []string{"--skill-id", "skill_demo", "--input", "private-fixture", "--answer-only"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, answerOnlyResponse)
			stdin := shellFileInput(t, []byte(tc.stdin))
			got := runShellFileCommand(t, server, stdin, nil, append([]string{"skills", "use"}, tc.args...)...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotEmpty(t, got.stderr)
			require.NotContains(t, got.stderr, "private-fixture")
			require.Empty(t, requests)
		})
	}
}

func TestMainSkillsUsePermissionFailure(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"error":{"type":"permission_error","message":"Hosted Shell unavailable"}}`, http.StatusForbidden)
	got := runReadableCommand(t, server, "skills", "use", "--skill-id", "skill_demo", "--model", "fake-model", "--input", "private-fixture")
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.Contains(t, got.stderr, "HTTP 403")
	require.Contains(t, got.stderr, "openai help permissions")
	require.NotContains(t, got.stderr, "Hosted Shell unavailable")
	require.NotContains(t, got.stderr, "private-fixture")
	require.Equal(t, "/responses", globalFlagsOneRequest(t, requests).path)
}

func TestMainSkillsUseHelp(t *testing.T) {
	server, requests := globalFlagsServer(t, "{}")
	stdin := shellFileInput(t, []byte("untouched"))
	got := runShellFileCommand(t, server, stdin, nil, "skills", "use", "--help")
	require.Zero(t, got.code, got.stderr)
	for _, clue := range []string{"openai skills use", "--skill-id", "--version", "--input"} {
		require.Contains(t, got.stdout, clue)
	}
	require.Empty(t, requests)
	left, err := io.ReadAll(stdin)
	require.NoError(t, err)
	require.Equal(t, "untouched", string(left))
}
