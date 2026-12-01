package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMainDispatchJSONLPipeWritesBeforeNextPageCompletes(t *testing.T) {
	release := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		switch after := r.URL.Query().Get("after"); after {
		case "":
			io.WriteString(w, resourceFilePage([]string{"file_first"}, true))
		case "file_first":
			// Only observing the first complete stdout line releases this page.
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			io.WriteString(w, resourceFilePage([]string{"file_second"}, false))
		default:
			t.Errorf("unexpected cursor: %q", after)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	t.Cleanup(server.Close)
	t.Cleanup(func() { close(release) })
	child, stdout, stderr, ctx := startStreamingTextCommand(t, server,
		"--format", "jsonl", "files", "list", "--limit", "1", "--max-items", "2")
	reader := bufio.NewReader(stdout)
	first := make(chan string, 1)
	go func() {
		line, _ := reader.ReadString('\n')
		first <- line
	}()
	checkLine := func(line, wantID string) {
		t.Helper()
		var record struct{ ID string }
		if len(line) == 0 || line[len(line)-1] != '\n' || json.Unmarshal([]byte(line), &record) != nil || record.ID != wantID {
			t.Fatalf("expected JSONL record %s, got %q", wantID, line)
		}
	}
	select {
	case line := <-first:
		checkLine(line, "file_first")
	case <-ctx.Done():
		t.Fatal("first JSONL record was buffered while the next page waited")
	}
	release <- struct{}{}
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	checkLine(line, "file_second")
	rest, err := io.ReadAll(reader)
	if err != nil || len(rest) != 0 {
		t.Fatalf("unexpected remaining output %q: %v", rest, err)
	}
	if err := child.Wait(); err != nil || stderr.Len() != 0 {
		t.Fatalf("JSONL list failed: %v; stderr=%q", err, stderr.String())
	}
}
