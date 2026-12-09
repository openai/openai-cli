package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/openai/openai-cli/generated/commands"
	"github.com/stretchr/testify/require"
)

func TestMainRetiredAPIsNeverSendRequests(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); w.WriteHeader(http.StatusBadRequest) }))
	defer server.Close()
	for _, args := range [][]string{
		{"videos", "list"}, {"videos", "create", "--prompt", "synthetic-private"},
		{"beta", "assistants", "list"}, {"beta:assistants", "list"},
		{"beta", "threads", "create"}, {"beta:threads:runs", "list"},
		{"beta", "threads", "messages", "list"}, {"beta:threads:runs:steps", "list"},
		{"evals", "list"}, {"evals:runs", "create"},
		{"responses", "create", "--model", "model_synthetic", "--input", "hello", "--prompt.id", "synthetic-private"},
		{"beta:responses", "create", "--model", "model_synthetic", "--input", "hello", "--prompt", `{"id":"synthetic-private"}`},
		{"beta", "responses", "create", "--model", "model_synthetic", "--input", "hello", "--prompt.version", "synthetic-private"},
		{"realtime", "calls", "accept", "--call-id", "call_synthetic", "--model", "model_synthetic", "--prompt.variables", `{"topic":"synthetic-private"}`},
		{"realtime:calls", "accept", "--call-id", "call_synthetic", "--model", "model_synthetic", "--prompt", `{"id":"synthetic-private"}`},
	} {
		t.Run(strings.Join(args[:2], "/"), func(t *testing.T) {
			requests.Store(0)
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-key"}, append([]string{"openai"}, args...)...)
			require.NotZero(t, got.code)
			require.Empty(t, got.stdout)
			require.NotContains(t, got.stderr, "synthetic-private")
			require.Zero(t, requests.Load())
		})
	}
}

func TestMainRetirementPreservesSupportedFeatures(t *testing.T) {
	for _, args := range [][]string{
		{"responses", "create"}, {"beta", "responses", "create"},
		{"realtime", "calls", "accept"}, {"images", "generate"},
		{"audio", "transcriptions", "create"}, {"vector-stores", "search"},
		{"beta", "chatkit", "sessions", "create"}, {"beta:chatkit:sessions", "create"},
		{"beta", "chatkit", "threads", "list"}, {"beta", "chatkit", "sessions", "cancel"},
	} {
		got := runMainDispatch(t, "bash", append([]string{"openai", "help", "--all"}, args...)...)
		require.Zero(t, got.code, "%v: %s", args, got.stderr)
		if args[0] == "images" || args[0] == "audio" {
			require.Contains(t, got.stdout, "--prompt")
		}
		if args[0] == "responses" {
			require.Contains(t, got.stdout, "--prompt-cache-key")
			require.NotContains(t, got.stdout, "--prompt.id")
		}
	}
}

func TestMainRetiredAPIsAbsentFromDiscovery(t *testing.T) {
	for _, name := range []string{"videos", "beta:assistants", "beta:threads", "beta:threads:runs", "evals"} {
		require.Nil(t, commands.Command.Command(name))
	}
	for _, args := range [][]string{{"openai", "--help"}, {"openai", "help", "beta"}} {
		got := runMainDispatch(t, "bash", args...)
		require.Zero(t, got.code)
		for _, text := range []string{"videos", "Assistants", "beta threads"} {
			require.NotContains(t, got.stdout, text)
		}
	}
	for _, style := range []string{"bash", "zsh", "fish", "pwsh"} {
		got := runMainDispatch(t, style, mainCompletionArgs(style, "beta", "")...)
		require.Zero(t, got.code)
		require.NotContains(t, got.stdout, "assistants")
		require.NotContains(t, "\n"+got.stdout, "\nthreads")
		require.Contains(t, got.stdout, "responses")
	}
}
