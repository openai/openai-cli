package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainYAMLStringTag(t *testing.T) {
	t.Run("path", func(t *testing.T) {
		server, requests := globalFlagsServer(t, `{"id":"00123","object":"file"}`)
		stdin := shellFileInput(t, []byte("file_id: !!str 00123"))
		got := runShellFileCommand(t, server, stdin, nil, "files", "retrieve")
		require.Zero(t, got.code, got.stderr)
		require.Equal(t, "/files/00123", globalFlagsOneRequest(t, requests).path)
	})
	t.Run("body", func(t *testing.T) {
		server, requests := globalFlagsServer(t, `{"object":"response","output":[]}`)
		stdin := shellFileInput(t, []byte("model: demo\ninput: !!str 00123\nmetadata: {run: !!str null}"))
		got := runShellFileCommand(t, server, stdin, nil, "responses", "create", "--request-file", "-")
		require.Zero(t, got.code, got.stderr)
		require.JSONEq(t, `{"model":"demo","input":"00123","metadata":{"run":"null"}}`, string(globalFlagsOneRequest(t, requests).body))
	})
	t.Run("filter", func(t *testing.T) {
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			assert.Equal(t, url.Values{"metadata[run]": {"null"}}, r.URL.Query())
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, completionLastPage)
		}))
		defer server.Close()
		stdin := shellFileInput(t, []byte("metadata: {run: !!str null}"))
		got := runMainDispatchWithStdin(t, "bash", globalFlagsEnv(server), stdin,
			"openai", "chat", "completions", "export", "-o", "-", "--request-file", "-")
		require.Zero(t, got.code, got.stderr)
		require.EqualValues(t, 1, calls.Load())
	})
}
