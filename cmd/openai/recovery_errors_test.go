package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMainRecoveryCommandSuggestions(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"login guidance", []string{"auth", "login"}, "This CLI uses an API key. Open the setup guide with\n  openai help setup"},
		{"login shorthand", []string{"login"}, "This CLI uses an API key. Open the setup guide with\n  openai help setup"},
		{"auth help", []string{"help", "auth", "login"}, "This CLI uses an API key. Open the setup guide with\n  openai help setup"},
		{"auth private operand", []string{"auth", "login", "synthetic-private-value"}, "This CLI uses an API key. Open the setup guide with\n  openai help setup"},
		{"unknown auth command", []string{"auth", "xyz"}, "Unknown command. Run openai help auth to see commands."},
		{"login outside auth", []string{"models", "login"}, "Unknown command. Run openai help models to see commands."},
		{"root suffix", []string{"modles", "list"}, "Unknown command. Run this help command to check the spelling.\n  openai help models list\nEdit your original command and run it again with the same options and arguments."},
		{"nested suffix", []string{"audio", "transcriptons", "create"}, "Unknown command. Run this help command to check the spelling.\n  openai help audio transcriptions create\nEdit your original command and run it again with the same options and arguments."},
		{"nested operation", []string{"files", "lsit"}, "Unknown command. Run this help command to check the spelling.\n  openai help files list\nEdit your original command and run it again with the same options and arguments."},
		{"help suffix", []string{"help", "modles", "list"}, "Unknown help topic. Run this help command to check the spelling.\n  openai help models list"},
		{"help is not a help topic", []string{"help", "hepl"}, "Unknown help topic. Run openai help to see commands."},
		{"explore help spelling", []string{"help", "explroe"}, "Unknown help topic. Run this help command to check the spelling.\n  openai help explore"},
		{"nested help", []string{"audio", "help", "transcriptons", "create"}, "Unknown help topic. Run this help command to check the spelling.\n  openai help audio transcriptions create"},
		{"help flag", []string{"--help", "modles", "list"}, "Unknown help topic. Run this help command to check the spelling.\n  openai help models list"},
		{"false help", []string{"--help=false", "modles", "list"}, "Unknown command. Run this help command to check the spelling.\n  openai help models list\nEdit your original command and run it again with the same options and arguments."},
		{"flag boundary", []string{"modles", "list", "--api-key", "synthetic-private-key"}, "Unknown command. Run this help command to check the spelling.\n  openai help models list\nEdit your original command and run it again with the same options and arguments."},
		{"operand boundary", []string{"modles", "list", "synthetic-private-value", "delete"}, "Unknown command. Run this help command to check the spelling.\n  openai help models list\nEdit your original command and run it again with the same options and arguments."},
		{"unrecognized suffix", []string{"modles", "synthetic-private-value", "list"}, "Unknown command. Run this help command to check the spelling.\n  openai help models\nEdit your original command and run it again with the same options and arguments."},
		{"help-looking credential", []string{"--api-key=--help", "modles", "list"}, "Unknown command. Run this help command to check the spelling.\n  openai help models list\nEdit your original command and run it again with the same options and arguments."},
		{"private command", []string{"https://user:synthetic-private-key@example.invalid/?token=secret\x1b[31m"}, "Unknown command. Run openai help to see commands."},
	} {
		for _, format := range []string{"text", "json", "jsonl"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				args := append([]string{"openai", "--format-error", format}, tc.args...)
				got := runMainDispatch(t, "bash", args...)
				if got.code != 3 || got.stdout != "" {
					t.Fatalf("result = %+v; want status 3 and stderr only", got)
				}
				message := got.stderr
				if format != "text" {
					payload := decodeMainStructuredError(t, format, message)
					message, _ = payload["message"].(string)
				}
				if strings.TrimSpace(message) != tc.want {
					t.Errorf("message = %q; want %q", message, tc.want)
				}
				if strings.Contains(got.stderr, "synthetic-private-") || strings.ContainsRune(got.stderr, '\x1b') {
					t.Errorf("unsafe diagnostic = %q", got.stderr)
				}
			})
		}
	}
}

func TestMainRecoveryFileOptionsAcrossFamilies(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { requests.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	missing := filepath.Join(t.TempDir(), "synthetic-private-key\x1b[31m.txt")
	for _, tc := range []struct {
		name   string
		args   []string
		stdin  string
		option string
	}{
		{name: "positional upload", args: []string{"files", "upload", missing, "--purpose", "user_data"}, option: "--file"},
		{name: "generated upload", args: []string{"files", "create", "--file", missing, "--purpose", "user_data"}, option: "--file"},
		{name: "audio upload", args: []string{"audio", "transcribe", "--file", missing, "--model", "synthetic-model"}, option: "--file"},
		{name: "upload part", args: []string{"uploads", "parts", "create", "--upload-id", "synthetic-upload", "--data", missing}, option: "--data"},
		{name: "JSON file", args: []string{"responses", "create", "--model", "synthetic-model", "--input", "@" + missing}, option: "--input"},
		{name: "query file", args: []string{"files", "list", "--after", "@" + missing}, option: "--after"},
		{name: "piped file", args: []string{"files", "upload"}, stdin: recoveryJSON(t, map[string]any{"file": missing, "purpose": "user_data"}), option: "--file"},
		{name: "nested field", args: []string{"chat", "completions", "create", "--model", "synthetic-model", "--message", recoveryJSON(t, map[string]any{"role": "user", "content": "@" + missing})}, option: "--message"},
	} {
		for _, format := range []string{"text", "json", "jsonl", "yaml"} {
			t.Run(tc.name+"/"+format, func(t *testing.T) {
				var stdin *os.File
				if tc.stdin != "" {
					path := filepath.Join(t.TempDir(), "request.json")
					if err := os.WriteFile(path, []byte(tc.stdin), 0600); err != nil {
						t.Fatal(err)
					}
					var err error
					stdin, err = os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					defer stdin.Close()
				}
				args := append([]string{"openai", "--base-url", server.URL, "--format-error", format}, tc.args...)
				got := runMainDispatchWithStdin(t, "bash", nil, stdin, args...)
				if got.code != 1 || got.stdout != "" {
					t.Fatalf("result = %+v; want status 1 and stderr only", got)
				}
				message := got.stderr
				if format != "text" {
					payload := decodeMainStructuredError(t, format, message)
					message, _ = payload["message"].(string)
				}
				want := "Could not open the file for " + tc.option + ". Check the path and permissions."
				if strings.TrimSpace(message) != want {
					t.Errorf("message = %q; want %q", message, want)
				}
				if strings.Contains(got.stderr, "synthetic-private-") || strings.Contains(got.stderr, filepath.Dir(missing)) || strings.ContainsRune(got.stderr, '\x1b') {
					t.Errorf("unsafe diagnostic = %q", got.stderr)
				}
			})
		}
	}
	if requests.Load() != 0 {
		t.Errorf("local file failures sent %d requests", requests.Load())
	}
}

func recoveryJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
