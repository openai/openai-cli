package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainSchemaCandidateRetention(t *testing.T) {
	rejected := `{"type":"object","properties":{"answer":{"type":"string"}}}`
	cases := []struct {
		name, document, response string
		keep, saved, valid       bool
	}{
		{"default discards", rejected, "", false, false, false},
		{"opt in retains", rejected, "", true, true, false},
		{"duplicate keys", `{"type":"object","type":"object"}`, "", true, false, false},
		{"malformed", `{"type":`, "", true, false, false},
		{"array root", `[]`, "", true, false, false},
		{"oversized", `{"x":"` + strings.Repeat("x", 262144) + `"}`, "", true, false, false},
		{"incomplete response", "", `{"status":"incomplete","output":[]}`, true, false, false},
		{"valid schema", schemaTestDocument, "", true, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				response := tc.response
				if response == "" {
					response = schemaTestResponse(tc.document)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, response)
			}))
			defer server.Close()
			dir := t.TempDir()
			path := filepath.Join(dir, "candidate.json")
			args := schemaTestArgs(path)
			if tc.keep {
				args = append(args, "--keep-candidate")
			}
			got := runMainDispatchWithEnv(t, "bash", schemaTestEnv(server), args...)
			require.EqualValues(t, 1, calls.Load(), got.stderr)
			require.NotContains(t, got.stdout+got.stderr, "synthetic-private")
			if tc.valid {
				require.Zero(t, got.code, got.stderr)
				require.NotEmpty(t, got.stdout)
			} else {
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
			}
			data, readErr := os.ReadFile(path)
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			if tc.saved {
				require.NoError(t, readErr)
				require.Equal(t, tc.document, string(data))
				require.Len(t, entries, 1)
				if !tc.valid {
					require.Contains(t, strings.ToLower(got.stderr), "candidate")
					require.Contains(t, got.stderr, "schema check")
					checked := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=::broken"}, "openai", "schema", "check", "--file", path)
					require.NotZero(t, checked.code)
				}
			} else {
				require.True(t, os.IsNotExist(readErr))
				require.Empty(t, entries)
			}
		})
	}
}

func TestMainSchemaCandidatePreservesCompetingDestination(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "candidate.json")
	rejected := `{"type":"object","properties":{"answer":{"type":"string"}}}`
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if err := os.WriteFile(path, []byte("competitor"), 0600); err != nil {
			t.Errorf("create competing destination: %v", err)
			http.Error(w, "fixture failure", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, schemaTestResponse(rejected))
	}))
	defer server.Close()
	args := append(schemaTestArgs(path), "--keep-candidate")
	got := runMainDispatchWithEnv(t, "bash", schemaTestEnv(server), args...)
	require.EqualValues(t, 1, calls.Load(), got.stderr)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.NotContains(t, got.stderr, "Candidate saved")
	require.Contains(t, got.stderr, "No schema was saved")
	require.Contains(t, got.stderr, "additionalProperties")
	require.Contains(t, got.stderr, "candidate failed local checks")
	require.NotContains(t, got.stderr, "synthetic-private")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "competitor", string(data))
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
}

func TestMainSchemaCandidateJSONError(t *testing.T) {
	rejected := `{"type":"object","properties":{"synthetic-private":{"type":"string"}}}`
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, schemaTestResponse(rejected))
	}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "candidate.json")
	args := append(schemaTestArgs(path), "--keep-candidate", "--format-error", "json")
	got := runMainDispatchWithEnv(t, "bash", schemaTestEnv(server), args...)
	require.EqualValues(t, 1, calls.Load(), got.stderr)
	require.NotZero(t, got.code)
	require.Empty(t, got.stdout)
	require.True(t, json.Valid([]byte(got.stderr)), got.stderr)
	require.Contains(t, strings.ToLower(got.stderr), "candidate")
	require.Contains(t, got.stderr, "schema check")
	require.Contains(t, got.stderr, "additionalProperties")
	require.NotContains(t, got.stderr, "synthetic-private")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, rejected, string(data))
}
