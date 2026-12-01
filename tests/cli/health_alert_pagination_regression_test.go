package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-cli/internal/mocktest"
)

func TestHealthRuleEmptyPages(t *testing.T) {
	name := "openai"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binary := filepath.Join(t.TempDir(), name)
	mocktest.CopyCLI(t, binary)
	for _, scope := range []string{"organization", "project"} {
		for _, mode := range []string{"cycle", "retry"} {
			t.Run(scope+"/"+mode, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					attempt := calls.Add(1)
					if mode == "retry" && r.URL.Query().Get("page") == "A" {
						if attempt == 2 {
							w.Header().Set("retry-after-ms", "1")
							http.Error(w, "retry", 500)
							return
						}
						w.Header().Set("Content-Type", "application/json")
						if _, err := fmt.Fprint(w, `{"data":[{"id":"found_rule"}],"has_more":false,"next":null}`); err != nil {
							t.Error(err)
						}
						return
					}
					if attempt > 3 {
						http.Error(w, "cursor repeated", 400)
						return
					}
					next := "A"
					if r.URL.Query().Get("page") == "A" {
						next = "B"
					}
					w.Header().Set("Content-Type", "application/json")
					if _, err := fmt.Fprintf(w, `{"data":[],"has_more":true,"next":%q}`, next); err != nil {
						t.Error(err)
					}
				}))
				defer server.Close()
				args := []string{"--base-url", server.URL, "--admin-api-key", "test", "--format", "json"}
				if scope == "project" {
					args = append(args, "admin:organization:projects:health:alert-rules", "list", "--project-id", "proj_owner")
				} else {
					args = append(args, "admin:organization:health:alert-rules", "list")
				}
				ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
				defer cancel()
				out, err := exec.CommandContext(ctx, binary, append(args, "--max-items", "1")...).CombinedOutput()
				if mode == "retry" {
					if err != nil || !bytes.Contains(out, []byte("found_rule")) || calls.Load() != 3 {
						t.Fatalf("expected rule after retry, got %d requests and %s (%v)", calls.Load(), out, err)
					}
					return
				}
				if err == nil || ctx.Err() != nil || calls.Load() != 3 {
					t.Fatalf("expected a cycle error after three requests, got %d requests and %s (%v)", calls.Load(), out, err)
				}
			})
		}
	}
}
