package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMainBatchCreateEndpointHelp(t *testing.T) {
	got := runMainDispatch(t, "bash", "openai", "help", "--all", "batches", "create")
	if got.code != 0 || got.stderr != "" {
		t.Fatalf("batch create help failed: %+v", got)
	}
	output := strings.Join(strings.Fields(got.stdout), " ")
	for _, want := range []string{"/v1/images/generations", "/v1/images/edits", "50,000", "legacy /v1/videos endpoint only with compatible servers"} {
		if !strings.Contains(output, want) {
			t.Errorf("missing %q in batch create help: %s", want, output)
		}
	}
}

func TestMainBatchHelpDiscoveryIsOffline(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	defer server.Close()
	for _, args := range [][]string{{"batches"}, {"batches", "--help"}, {"help", "batches"}, {"explore", "batches"}, {"batches", "browse", "--help"}, {"help", "--all", "batches", "browse"}} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", []string{
				"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=synthetic-batch-help-key",
			}, append([]string{"openai"}, args...)...)
			if got.code != 0 || got.stderr != "" {
				t.Fatalf("offline discovery failed: %+v", got)
			}
			expected := []string{"batches browse", "batches submit requests.jsonl"}
			if len(args) == 3 && args[1] == "browse" {
				expected = []string{"Ctrl+N", "openai help --all batches browse"}
			}
			if len(args) == 4 && args[3] == "browse" {
				expected = []string{"Ctrl+N", "CSV text column", "Enter or Ctrl+S", "View rows with answers", "save a spreadsheet"}
			}
			output := strings.Join(strings.Fields(got.stdout), " ")
			for _, want := range expected {
				if !strings.Contains(output, want) {
					t.Errorf("discovery omitted %q:\n%s", want, got.stdout)
				}
			}
			if strings.Contains(got.stdout, "synthetic-batch-help-key") {
				t.Error("discovery exposed configured credentials")
			}
		})
	}
	if requests.Load() != 0 {
		t.Fatalf("offline discovery made %d API requests", requests.Load())
	}
}
