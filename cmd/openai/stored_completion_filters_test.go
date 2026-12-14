package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const matchingStoredCompletion = `{"id":"target","created":1704067200,"choices":[{"message":{"content":"Delivered in Zürich"}},{"message":{"content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"ship","arguments":"{\"city\":\"Bern\"}"}}]}}],"metadata":{"run":"a & b"},"extra":9007199254740993}`

func TestStoredCompletionLocalFiltersAcrossPages(t *testing.T) {
	// All records on the first page fail locally. Only the matching candidate
	// should cause a message lookup, with its own cursor and no list filters.
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "Bearer sk-fake-readable-test", r.Header.Get("Authorization"))
		assert.Equal(t, "test-project", r.Header.Get("OpenAI-Project"))
		assert.Equal(t, "local", r.Header.Get("X-Fixture"))
		var response string
		step := requests.Add(1)
		switch step {
		case 1, 2:
			cursor := "start"
			response = `{"data":[{"id":"old","created":1704067199}],"has_more":true}`
			if step == 2 {
				cursor = "old"
				response = `{"data":[` + matchingStoredCompletion + `],"has_more":false}`
			}
			assert.Equal(t, "/chat/completions", r.URL.Path)
			assert.Equal(t, url.Values{"model": {"model-demo"}, "metadata[run]": {"a & b"}, "after": {cursor}, "limit": {"1"}, "order": {"desc"}}, r.URL.Query())
		case 3, 4:
			assert.Equal(t, "/chat/completions/target/messages", r.URL.Path)
			if step == 3 {
				assert.Empty(t, r.URL.Query())
				response = `{"data":[{"id":"first","content":"No match"}],"has_more":true}`
			} else {
				assert.Equal(t, url.Values{"after": {"first"}}, r.URL.Query())
				response = `{"data":[{"id":"second","content":null,"content_parts":[{"type":"text","text":"Private Parcel Καφές"}]}],"has_more":true}`
			}
		default:
			t.Errorf("unexpected request %v", r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, response)
	}))
	defer server.Close()
	file := filepath.Join(t.TempDir(), "matched.jsonl")
	got := runReadableCommand(t, server, "--project", "test-project", "--header", "X-Fixture: local",
		"chat", "completions", "export", "-o", file, "--model", "model-demo", "--metadata", `{"run":"a & b"}`,
		"--limit", "1", "--order", "desc", "--after", "start", "--from", "2024-01-01", "--to", "2024-01-02",
		"--output-contains", "ZÜRICH", "--tool", "ship", "--tool-call-contains", "bern", "--input-contains", "parcel ΚΑΦΈΣ")
	require.Equal(t, mainDispatchResult{0, "", "Saved " + file + "\nStored completions: 1\nAll pages fetched.\n"}, got)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, matchingStoredCompletion+"\n", string(data))
	require.EqualValues(t, 4, requests.Load())
}

func TestStoredCompletionLocalFilters(t *testing.T) {
	const noCalls = `{"id":"none","created":1704153600,"choices":[{"message":{"refusal":"No Thanks","content":null}}]}`
	const page = `{"data":[` + matchingStoredCompletion + `,` + noCalls + `],"has_more":false}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/chat/completions", r.URL.Path)
		assert.Empty(t, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, page)
	}))
	defer server.Close()
	for _, tc := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"inclusive", []string{"--from", "2024-01-02"}, noCalls},
		{"exclusive", []string{"--to", "2024-01-02"}, matchingStoredCompletion},
		{"earliest date", []string{"--to", "0001-01-01"}, ""},
		{"presence", []string{"--has-tool-calls"}, matchingStoredCompletion},
		{"absence", []string{"--no-tool-calls"}, noCalls},
		{"explicit absence", []string{"--has-tool-calls=false"}, noCalls},
		{"explicit presence", []string{"--no-tool-calls=false"}, matchingStoredCompletion},
		{"absence with text", []string{"--no-tool-calls", "--output-contains", "thanks"}, noCalls},
		{"presence with name", []string{"--has-tool-calls", "--tool", "ship"}, matchingStoredCompletion},
		{"name is exact", []string{"--tool", "Ship"}, ""},
		{"argument", []string{"--tool-call-contains", "BERN"}, matchingStoredCompletion},
		{"call ID", []string{"--tool-call-contains", "call_1"}, matchingStoredCompletion},
		{"refusal", []string{"--output-contains", "thanks"}, noCalls},
		{"no metadata match", []string{"--output-contains", "a & b"}, ""},
		{"skip input", []string{"--output-contains", "not present", "--input-contains", "text"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runReadableCommand(t, server, append([]string{"chat:completions", "export", "-o", "-", "--quiet"}, tc.flags...)...)
			want := tc.want
			if want != "" {
				want += "\n"
			}
			require.Equal(t, mainDispatchResult{0, want, ""}, got)
		})
	}
}

func TestStoredCompletionInputFailure(t *testing.T) {
	for _, failure := range []string{"missing data", "denied", "repeated cursor", "invalid content", "duplicate content"} {
		t.Run(failure, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				var body string
				switch r.URL.Path {
				case "/chat/completions":
					body = `{"data":[{"id":"ok"},{"id":"bad"}],"has_more":false}`
				case "/chat/completions/ok/messages":
					body = `{"data":[{"id":"m1","content":"private"}],"has_more":false}`
				case "/chat/completions/bad/messages":
					body = `{"data":[{"id":"m1","content":"unrelated"}],"has_more":true}`
					if r.URL.Query().Get("after") == "m1" {
						switch failure {
						case "denied":
							w.WriteHeader(http.StatusForbidden)
							body = `{"error":{"message":"private"}}`
						case "missing data":
							body = `{"has_more":false}`
						case "invalid content":
							body = `{"data":[{"id":"m2","content":12}],"has_more":false}`
						case "duplicate content":
							body = `{"data":[{"id":"m2","content":"private","content":"other"}],"has_more":false}`
						}
					}
				default:
					t.Errorf("unexpected request %v", r.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
				_, _ = io.WriteString(w, body)
			}))
			defer server.Close()
			dir := t.TempDir()
			for _, dest := range []string{filepath.Join(dir, "filtered.jsonl"), "-"} {
				got := runReadableCommand(t, server, "chat", "completions", "export", "-o", dest, "--input-contains", "private")
				require.Equal(t, 1, got.code)
				require.NotContains(t, got.stderr, "private")
				require.NotContains(t, got.stderr, "All pages fetched.")
				if dest == "-" {
					require.Equal(t, "{\"id\":\"ok\"}\n", got.stdout)
					require.Contains(t, got.stderr, "Complete records written: 1")
				} else {
					require.Empty(t, got.stdout)
					require.Contains(t, got.stderr, "No destination file was created")
				}
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Empty(t, entries)
			}
		})
	}
}
