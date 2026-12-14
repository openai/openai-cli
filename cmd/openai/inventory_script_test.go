package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// Exercise the production process boundary: scripts must receive one JSON
// document even when a later page is denied, and must also see a failing exit.
func TestInventoryScriptExport(t *testing.T) {
	for _, denied := range []bool{false, true} {
		t.Run(fmt.Sprintf("later_page_denied_%t", denied), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				page := calls.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/files" {
					t.Error("inventory used an unreviewed operation")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.Header.Get("Authorization") != "Bearer synthetic-inventory-api-key" {
					t.Error("inventory did not preserve project/API credential selection")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("X-Request-ID", "synthetic-private-header")
				w.Header().Set("X-Should-Retry", "false")
				if page == 1 {
					if r.URL.Query().Get("after") != "" {
						t.Error("first page unexpectedly has a continuation")
					}
					fmt.Fprintf(w, `{"object":"list","data":[{"id":"file_synthetic","object":"file","bytes":42,"created_at":1700000000,"purpose":"batch","status":"processed","filename":"synthetic-private-filename","redacted":"synthetic-private-redacted","future":{"token":"synthetic-private-unknown"}}],"first_id":"file_synthetic","last_id":"file_synthetic","has_more":%t}`, denied)
					return
				}
				if !denied || page != 2 || r.URL.Query().Get("after") != "file_synthetic" {
					t.Error("unexpected pagination request")
				}
				w.WriteHeader(http.StatusForbidden)
				fmt.Fprint(w, `{"error":{"message":"synthetic-private-error-body","type":"permission_error","code":"synthetic-private-error-code"}}`)
			}))
			defer server.Close()
			result := runInventoryScript(t, server.URL)
			wantCalls := int32(1)
			if denied {
				wantCalls = 2
			}
			if calls.Load() != wantCalls || (result.code != 0) != denied {
				t.Fatalf("unexpected process outcome: exit=%d calls=%d", result.code, calls.Load())
			}
			decoder := json.NewDecoder(strings.NewReader(result.stdout))
			var report map[string]any
			if err := decoder.Decode(&report); err != nil || report == nil {
				t.Fatal("stdout is not a JSON report")
			}
			if complete, ok := report["complete"].(bool); !ok || complete == denied {
				t.Error("report completion does not match process outcome")
			}
			families, ok := report["families"].([]any)
			if !ok {
				t.Fatal("report omitted per-family outcomes")
			}
			foundFiles := false
			for _, entry := range families {
				family, ok := entry.(map[string]any)
				if !ok || family["name"] != "files" {
					continue
				}
				foundFiles = true
				wantStatus := "complete"
				if denied {
					wantStatus = "permission_denied"
				}
				if family["selected"] != true || family["complete"] != !denied || family["status"] != wantStatus {
					t.Error("files family outcome does not match fixture")
				}
			}
			if !foundFiles {
				t.Error("report omitted selected files family")
			}
			var trailing any
			if decoder.Decode(&trailing) != io.EOF {
				t.Error("stdout contains data after the JSON report")
			}
			if !strings.Contains(result.stdout, "file_synthetic") || !strings.Contains(result.stdout, "proj_synthetic") {
				t.Error("report lost safe resource or project context")
			}
			if denied && !strings.Contains(result.stderr, "Check credentials, permissions, and connectivity before retrying.") {
				t.Error("incomplete report did not provide general recovery guidance")
			}
			assertInventoryScriptRedacted(t, result)
		})
	}
}

func TestInventoryScriptLargePages(t *testing.T) {
	// Exercise both a large ignored field and a large aggregate without retaining a capture.
	padding := strings.Repeat("x", 4<<20)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := calls.Add(1)
		if page > 17 || r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Error("unexpected inventory request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"object":"list","data":[{"filename":"synthetic-private-%s","object":"file","id":"file_%d"}],"has_more":%t,"last_id":"file_%d"}`, padding, page, page < 17, page)
	}))
	defer server.Close()
	result := runInventoryScript(t, server.URL)
	assertInventoryScriptRedacted(t, result)
	if result.code != 0 || calls.Load() != 17 || !json.Valid([]byte(result.stdout)) ||
		!strings.Contains(result.stdout, `"complete":true`) || !strings.Contains(result.stdout, `"pages":17`) ||
		!strings.Contains(result.stdout, `"file_17"`) || strings.Count(result.stdout, `"object":"file"`) != 17 {
		t.Fatalf("incomplete large export: exit=%d calls=%d", result.code, calls.Load())
	}
}

func TestInventoryScriptDebugRejectsBeforeRequest(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	result := runInventoryScript(t, server.URL, "--debug")
	if result.code == 0 || result.stdout != "" || calls.Load() != 0 {
		t.Fatalf("debug was not rejected before collection: exit=%d calls=%d stdout_bytes=%d", result.code, calls.Load(), len(result.stdout))
	}
	assertInventoryScriptRedacted(t, result)
}

func runInventoryScript(t *testing.T, endpoint string, rootFlags ...string) mainDispatchResult {
	t.Helper()
	args := append([]string{"openai", "--format", "json", "--format-error", "json"}, rootFlags...)
	args = append(args, "inventory", "export", "--project-id", "proj_synthetic", "--only", "files")
	return runMainDispatchWithEnv(t, "bash", []string{
		"OPENAI_BASE_URL=" + endpoint,
		"OPENAI_API_KEY=synthetic-inventory-api-key",
		"OPENAI_ADMIN_KEY=synthetic-inventory-admin-key",
		"OPENAI_PROJECT_ID=proj_synthetic",
		"OPENAI_CLI_NO_UPDATE_CHECK=1",
	}, args...)
}

func assertInventoryScriptRedacted(t *testing.T, result mainDispatchResult) {
	t.Helper()
	for _, forbidden := range []string{"synthetic-private-", "synthetic-inventory-api-key", "synthetic-inventory-admin-key"} {
		if strings.Contains(result.stdout, forbidden) || strings.Contains(result.stderr, forbidden) {
			t.Error("inventory exposed a synthetic private marker")
		}
	}
}
