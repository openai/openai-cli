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
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoredCompletionExportWaitsForFilters(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/chat/completions", r.URL.Path)
		cursor, page := "start", completionFirstPage
		if calls.Add(1) >= 2 {
			cursor, page = "chatcmpl_one", completionLastPage
		}
		assert.Equal(t, url.Values{"model": {"model-demo"}, "metadata[run]": {"a & b"},
			"after": {cursor}, "order": {"desc"}, "limit": {"1"}}, r.URL.Query())
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, page)
	}))
	defer server.Close()

	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	defer writer.Close()
	// Hold stdin open without any data until after the ordinary pipe probe.
	written := make(chan error, 1)
	time.AfterFunc(350*time.Millisecond, func() {
		_, err := io.WriteString(writer, `{"model":"model-demo","metadata":{"run":"a & b"},"after":"start","order":"asc","limit":1}`)
		writer.Close()
		written <- err
	})
	env := globalFlagsEnv(server)
	got := runMainDispatchWithStdin(t, "bash", env, reader, "openai", "chat", "completions", "export",
		"--request-file", "-", "--order", "desc", "--output", "-")
	require.NoError(t, <-written)
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 2, calls.Load())
	require.Equal(t, "Stored completions: 2\nAll pages fetched.\n", got.stderr)
}

func TestStoredCompletionExportSkipsIdlePipeWithoutRequestFile(t *testing.T) {
	server, requests := globalFlagsServer(t, completionLastPage)
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	defer writer.Close()
	// Editors can leave a write end open for the entire invocation.
	got := runMainDispatchWithStdin(t, "bash", globalFlagsEnv(server), reader,
		"openai", "chat", "completions", "export", "--model", "model-demo", "-o", "-")
	require.Zero(t, got.code, got.stderr)
	require.Equal(t, "/chat/completions", globalFlagsOneRequest(t, requests).path)
}

func TestStoredCompletionExportNamedFilters(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "@untrusted-filter", r.URL.Query().Get("model"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, completionLastPage)
	}))
	defer server.Close()
	env := globalFlagsEnv(server, "OPENAI_UNTRUSTED_STDIN=true")
	path := filepath.Join(t.TempDir(), "filters.yaml")
	require.NoError(t, os.WriteFile(path, []byte("model: '@untrusted-filter'\n"), 0600))
	stdin := shellFileInput(t, []byte("unrelated"))
	got := runMainDispatchWithStdin(t, "bash", env, stdin, "openai", "chat:completions", "export", "--request-file", path, "-o", "-")
	require.Zero(t, got.code, got.stderr)
	require.EqualValues(t, 1, calls.Load())
	left, err := io.ReadAll(stdin)
	require.NoError(t, err)
	require.Equal(t, "unrelated", string(left))
}

func TestStoredCompletionExportRejectsInvalidFilterDocument(t *testing.T) {
	server, requests := globalFlagsServer(t, `{"data":[],"has_more":false}`)
	env := globalFlagsEnv(server)
	for _, input := range []string{"", "[]", "model: a\n---\nmodel: b", `{"model":"a","model":"b"}`,
		`{"metadata":{"x":[]}}`, `{"tool":"private-marker"}`, `{"output":"private-marker"}`, `{"model":"@-"}`} {
		path := filepath.Join(t.TempDir(), "out.jsonl")
		got := runMainDispatchWithStdin(t, "bash", env, shellFileInput(t, []byte(input)),
			"openai", "chat:completions", "export", "--request-file", "-", "-o", path)
		require.NotZero(t, got.code, "input %q", input)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, "private-marker")
		require.NoFileExists(t, path)
		require.Empty(t, requests)
	}
}

func TestStoredCompletionExportRejectsMetadataText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "filters.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"metadata":""}`), 0600))
	for _, tc := range []struct {
		name, document string
		args           []string
	}{
		{"implicit", `{"metadata":"null"}`, []string{"chat", "completions", "export"}},
		{"explicit", `metadata: "#private-marker"`, []string{"chat:completions", "export", "--request-file", "-"}},
		{"named", "", []string{"chat", "completions", "export", "--request-file", path}},
		{"encoded object", `{"metadata":"{run: private-marker}"}`, []string{"chat:completions", "export"}},
	} {
		for _, untrusted := range []string{"false", "true"} {
			t.Run(tc.name+"/untrusted="+untrusted, func(t *testing.T) {
				server, requests := globalFlagsServer(t, completionLastPage)
				env := globalFlagsEnv(server, "OPENAI_UNTRUSTED_STDIN="+untrusted)
				args := append([]string{"openai"}, tc.args...)
				stdin := shellFileInput(t, []byte(tc.document))
				dest := filepath.Join(t.TempDir(), "out.jsonl")
				got := runMainDispatchWithStdin(t, "bash", env, stdin, append(args, "-o", dest)...)
				require.Empty(t, requests)
				require.NoFileExists(t, dest)
				require.Equal(t, 1, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "metadata")
				require.NotContains(t, got.stderr, "private-marker")
			})
		}
	}
}

func TestStoredCompletionExportRejectsInvalidMetadataFlag(t *testing.T) {
	filters := filepath.Join(t.TempDir(), "filters.json")
	require.NoError(t, os.WriteFile(filters, []byte(`{"metadata":{"run":"demo"}}`), 0600))
	for _, tc := range []struct {
		name, value string
	}{
		{"empty", ""},
		{"whitespace", "  \n"},
		{"comment", "# private-marker"},
		{"empty document", "---\n...\n"},
		{"leading empty document", "---\n---\nrun: private-marker"},
		{"extra object", "{}\n---\nrun: private-marker"},
		{"trailing empty document", "run: private-marker\n---\n"},
		{"trailing document after null", "null\n---\nrun: private-marker"},
		{"quoted null", `"null"`},
		{"tilde", "~"},
		{"uppercase null", "NULL"},
		{"duplicate key", `{"run":"private-marker","run":"demo"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, completionLastPage)
			dest := filepath.Join(t.TempDir(), "out.jsonl")
			for _, args := range [][]string{
				{"chat", "completions", "export", "--metadata", tc.value},
				{"chat:completions", "export", "--request-file", filters, "--metadata=" + tc.value},
			} {
				got := runReadableCommand(t, server, append(args, "-o", dest)...)
				require.Empty(t, requests)
				require.NoFileExists(t, dest)
				require.NotZero(t, got.code)
				require.Empty(t, got.stdout)
				require.Contains(t, got.stderr, "metadata")
				require.NotContains(t, got.stderr, "private-marker")
			}
		})
	}
}

func TestStoredCompletionExportEffectiveMetadata(t *testing.T) {
	for _, tc := range []struct {
		document string
		flags    []string
		want     url.Values
	}{
		{`{"metadata":null}`, nil, url.Values{}},
		{`{"metadata":{}}`, nil, url.Values{}},
		{`{"metadata":{"run":"null"}}`, nil, url.Values{"metadata[run]": {"null"}}},
		{`{"metadata":{"run":"clear-with-null"}}`, []string{"--metadata", "null"}, url.Values{}},
		{`{"metadata":{"run":"clear-with-object"}}`, []string{"--metadata", "{}"}, url.Values{}},
		{`{"metadata":{"run":"tagged"}}`, []string{"--metadata", "---\nrun: !!str 00123\n..."}, url.Values{"metadata[run]": {"00123"}}},
		{`{"metadata":{"run":"block"}}`, []string{"--metadata", "run: |-\n  demo\n  ---\n  next"}, url.Values{"metadata[run]": {"demo\n---\nnext"}}},
		{`{"metadata":"#ignored"}`, []string{"--metadata", `{"run":"demo"}`}, url.Values{"metadata[run]": {"demo"}}},
	} {
		t.Run(tc.document, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.Equal(t, tc.want, r.URL.Query())
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, completionLastPage)
			}))
			defer server.Close()
			args := append([]string{"openai", "chat", "completions", "export", "--request-file", "-", "-o", "-"}, tc.flags...)
			got := runMainDispatchWithStdin(t, "bash", globalFlagsEnv(server), shellFileInput(t, []byte(tc.document)), args...)
			require.Zero(t, got.code, got.stderr)
			require.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestStoredCompletionExportRejectsCompetingInputs(t *testing.T) {
	server, requests := globalFlagsServer(t, completionLastPage)
	for _, flags := range [][]string{{"--model", "@-"}, {"--request-file", "-"}} {
		const document = `{"model":"model-demo"}`
		stdin := shellFileInput(t, []byte(document))
		args := append([]string{"openai", "chat", "completions", "export", "--request-file", "-", "-o", "-"}, flags...)
		got := runMainDispatchWithStdin(t, "bash", globalFlagsEnv(server), stdin, args...)
		require.NotZero(t, got.code)
		require.Empty(t, got.stdout)
		require.Empty(t, requests)
		left, err := io.ReadAll(stdin)
		require.NoError(t, err)
		require.Equal(t, document, string(left))
	}
}
