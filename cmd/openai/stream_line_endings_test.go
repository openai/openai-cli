package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainStreamLineEndings(t *testing.T) {
	for _, tc := range []struct {
		name, event string
		code        int
	}{
		{"completed", `{"type":"response.completed","response":{"id":"resp_demo","status":"completed","output":[]}}`, 0},
		{"failed", `{"type":"response.failed","response":{"status":"failed"}}`, 1},
	} {
		for _, eol := range []string{"\r", "\r\n", "\n"} {
			t.Run(tc.name+"/"+strconv.Quote(eol), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					io.WriteString(w, "data: "+tc.event+eol+eol)
				}))
				defer server.Close()
				got := runReadableCommand(t, server, "responses", "create", "--input", "sample", "--stream=true", "--format", "jsonl")
				require.Equal(t, tc.event+"\n", got.stdout)
				require.Equal(t, tc.code, got.code, got.stderr)
			})
		}
	}
}
