package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDestructiveScriptJSON(t *testing.T) {
	const body = `{"id":"skill_test","deleted":true,"object":"skill.deleted","extra":"preserved"}`
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, "DELETE /v1/skills/skill_test", r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}))
	defer server.Close()
	got := runMainDispatchWithEnv(t, "", []string{"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_API_KEY=sk-fake-test"},
		"openai", "skills", "delete", "skill_test", "--format", "json")
	require.Zero(t, got.code)
	require.JSONEq(t, body, got.stdout)
	require.Empty(t, got.stderr)
	require.EqualValues(t, 1, requests.Load())
}
