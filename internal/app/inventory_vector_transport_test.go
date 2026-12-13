package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

func TestInventoryRejectsRedirects(t *testing.T) {
	for _, origin := range []string{"same", "other"} {
		t.Run(origin, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			root := inventoryTestRoot(t, &out)
			root.ErrWriter = &diagnostics
			var requests, forwarded atomic.Int32
			target := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				forwarded.Add(1)
				if r.Header.Get("Authorization") != "" || r.Header.Get("X-Private") != "" {
					t.Error("forwarded credentials to redirect target")
				}
				w.WriteHeader(http.StatusForbidden)
			})
			location := "/synthetic-private-target"
			if origin == "other" {
				other := httptest.NewServer(target)
				defer other.Close()
				location = other.URL + location
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/synthetic-private-target" {
					target.ServeHTTP(w, r)
					return
				}
				requests.Add(1)
				auth := "Bearer synthetic-api-credential"
				if r.URL.Path == "/v1/organization/projects/proj_synthetic/groups" {
					auth = "Bearer synthetic-admin-credential"
				}
				if r.Method != http.MethodGet || r.Header.Get("Authorization") != auth ||
					r.Header.Get("OpenAI-Project") != "proj_synthetic" || r.Header.Get("X-Private") != "synthetic-private-header" {
					t.Error("wrong method, credential or scope at redirect source")
				}
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/vector_stores":
					io.WriteString(w, `{"object":"list","data":[{"id":"vs_a","object":"vector_store"}],"has_more":false}`)
				case "/v1/organization/projects/proj_synthetic/groups", "/v1/vector_stores/vs_a/files":
					w.Header().Set("Location", location)
					w.WriteHeader(http.StatusTemporaryRedirect)
					io.WriteString(w, `{"message":"synthetic-private-body"}`)
				default:
					t.Error("unexpected inventory route")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()

			err := root.Run(t.Context(), []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/",
				"--header", "X-Private: synthetic-private-header", "inventory", "export", "--project-id", "proj_synthetic",
				"--family", "groups", "--family", "vector_store_files"})
			if err == nil || requests.Load() != 3 || forwarded.Load() != 0 {
				t.Fatalf("expected incomplete reads without redirects: source=%d target=%d", requests.Load(), forwarded.Load())
			}
			report := checkPartialInventory(t, &out, &diagnostics, err)
			groups := report.Get(`families.#(name=="groups")`)
			files := report.Get(`families.#(name=="vector_store_files")`)
			if groups.Get("status").Str != "request_failed" || groups.Get("http_status").Int() != http.StatusTemporaryRedirect ||
				files.Get("status").Str != "incomplete" || files.Get("parents.0.status").Str != "request_failed" ||
				files.Get("parents.0.http_status").Int() != http.StatusTemporaryRedirect {
				t.Error("missing redirect status for group or child read")
			}
		})
	}
}

func TestInventoryCancelStalledVectorFilePage(t *testing.T) {
	var out, diagnostics bytes.Buffer
	root := inventoryTestRoot(t, &out)
	root.ErrWriter = &diagnostics
	stalled, disconnected, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer synthetic-api-credential" ||
			r.Header.Get("OpenAI-Project") != "proj_synthetic" {
			t.Error("incorrect child request scope")
		}
		w.Header().Set("Content-Type", "application/json")
		after := r.URL.Query().Get("after")
		switch {
		case n == 1 && r.URL.Path == "/v1/vector_stores" && after == "":
			io.WriteString(w, `{"object":"list","data":[{"id":"vs_a","object":"vector_store"},{"id":"vs_b","object":"vector_store"}],"has_more":false}`)
		case n == 2 && r.URL.Path == "/v1/vector_stores/vs_a/files" && after == "":
			io.WriteString(w, `{"object":"list","data":[{"id":"file_a","object":"vector_store.file","vector_store_id":"vs_a","usage_bytes":0,"created_at":1,"status":"completed"}],"has_more":true,"last_id":"file_a"}`)
		case n == 3 && r.URL.Path == "/v1/vector_stores/vs_a/files" && after == "file_a":
			io.WriteString(w, `{"object":"list","data":[{"id":"synthetic-private-unfinished"`)
			if err := http.NewResponseController(w).Flush(); err != nil {
				t.Error("could not flush partial child body")
				return
			}
			close(stalled)
			select {
			case <-r.Context().Done():
				close(disconnected)
			case <-release:
			}
		default:
			t.Error("unexpected request during child cancellation")
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	defer close(release)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- root.Run(ctx, []string{"openai", "--profile", "", "--base-url", server.URL + "/v1/",
			"inventory", "export", "--project-id", "proj_synthetic", "--family", "vector_store_files"})
	}()
	select {
	case <-stalled:
		cancel()
	case <-done:
		t.Fatal("inventory exited before the child response stalled")
	case <-time.After(5 * time.Second):
		t.Fatal("child response did not start")
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not close the child request")
	}
	select {
	case err := <-done:
		if err == nil || requests.Load() != 3 {
			t.Fatal("cancellation succeeded or started another read")
		}
		report := checkPartialInventory(t, &out, &diagnostics, err)
		files := report.Get(`families.#(name=="vector_store_files")`)
		if files.Get("status").Str != "cancelled" || files.Get("complete").Raw != "false" ||
			files.Get("unattempted_parents").Int() != 1 || files.Get("parents.#").Int() != 1 ||
			files.Get("parents.0.id").Str != "vs_a" || files.Get("parents.0.status").Str != "cancelled" ||
			files.Get("parents.0.complete").Raw != "false" || files.Get("parents.0.pages").Int() != 1 ||
			files.Get("parents.0.items").Int() != 1 || files.Get("pages").Int() != 1 ||
			files.Get("items.#").Int() != 1 || files.Get("items.0.id").Str != "file_a" {
			t.Fatal("cancellation changed prior results or lost store coverage")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not return after cancellation")
	}
}

func checkPartialInventory(t *testing.T, out, diagnostics *bytes.Buffer, err error) gjson.Result {
	t.Helper()
	output := out.String() + diagnostics.String() + err.Error()
	for _, marker := range []string{"synthetic-private-", "synthetic-api-credential", "synthetic-admin-credential"} {
		if strings.Contains(output, marker) {
			t.Fatal("private fixture value reached inventory output or diagnostics")
		}
	}
	report := gjson.ParseBytes(out.Bytes())
	if !json.Valid(out.Bytes()) || report.Get("complete").Raw != "false" {
		t.Fatal("expected one incomplete JSON report")
	}
	return report
}
