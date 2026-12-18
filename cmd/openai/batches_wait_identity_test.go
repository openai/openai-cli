package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestMainBatchesWaitAmbiguousFileID(t *testing.T) {
	for _, tc := range []struct{ selection, other, first string }{
		{"output", "error", `"file_wrong"`},
		{"error", "output", `null`},
	} {
		t.Run(tc.selection, func(t *testing.T) {
			directory := t.TempDir()
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch r.URL.Path {
				case "/batches/batch_synthetic":
					w.Header().Set("Content-Type", "application/json")
					batch := batchesWorkflowResponse("completed", batchesWorkflowCounts)
					fmt.Fprintf(w, `{"%s\u005ffile_id":%s,%s`, tc.selection, tc.first, batch[1:])
				case "/files/file_" + tc.other + "/content":
					fmt.Fprint(w, batchesWorkflowContent)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			got := runReadableCommand(t, server, "batches", "wait", "batch_synthetic", "--output-dir", directory, "--format", "json")
			if got.code != 1 || requests.Load() != 2 || !json.Valid([]byte(got.stdout)) || !strings.Contains(got.stderr, "invalid "+tc.selection+" file ID") {
				t.Fatalf("result=%+v requests=%d", got, requests.Load())
			}
			data, err := os.ReadFile(filepath.Join(directory, tc.other+".jsonl"))
			if err != nil || string(data) != batchesWorkflowContent {
				t.Fatalf("valid file: %q %v", data, err)
			}
			if entries, err := os.ReadDir(directory); err != nil || len(entries) != 1 {
				t.Fatalf("unexpected files: %v %v", entries, err)
			}
		})
	}
}

func TestMainBatchesWaitAmbiguousOutcome(t *testing.T) {
	const counts = `{"total":1,"completed":1,"failed":0}`
	for _, tc := range []struct{ route, name, fields string }{
		{"wait", "status", `"status":"completed","status":"failed","request_counts":` + counts},
		{"retrieve", "escaped", `"status":"completed","st\u0061tus":"failed","request_counts":` + counts},
		{"submit", "counts", `"status":"completed","request_counts":` + counts + `,"request_counts":null`},
		{"submit", "receipt", `"status":"completed","status":"failed"`},
		{"submit", "without_wait", `"status":"completed","status":"failed"`},
		{"wait", "null_first", `"status":"completed","request_counts":null,"request_counts":` + counts},
		{"wait", "progress", `"status":"in_progress","status":"completed","request_counts":` + counts},
		{"wait", "total", `"status":"completed","request_counts":{"total":1,"total":2,"completed":1,"failed":0}`},
		{"wait", "completed", `"status":"completed","request_counts":{"total":1,"completed":1,"completed":0,"failed":0}`},
		{"wait", "failed", `"status":"completed","request_counts":{"total":1,"completed":1,"failed":0,"f\u0061iled":1}`},
	} {
		t.Run(tc.route+"/"+tc.name, func(t *testing.T) {
			response := `{"id":"batch_synthetic","output_file_id":"file_private","metadata":{"note":"keep me"},` + tc.fields + "}"
			wait := tc.name != "without_wait"
			receipt := tc.name == "receipt" || !wait
			if receipt {
				response = `{"id":"batch_synthetic","input_file_id":"file_input",` + tc.fields + "}"
			}
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "POST /files":
					fmt.Fprint(w, `{"id":"file_input"}`)
				case "POST /batches":
					if receipt {
						fmt.Fprint(w, response)
						return
					}
					fmt.Fprint(w, `{"id":"batch_synthetic","input_file_id":"file_input"}`)
				case "GET /batches/batch_synthetic":
					fmt.Fprint(w, response)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			dir := filepath.Join(t.TempDir(), "results")
			args := []string{"--format", "json", "--format-error", "json", "batches", tc.route}
			wantRequests := int32(1)
			switch tc.route {
			case "submit":
				args = append(args, simpleBatchPath(t, simpleBatchInput))
				if wait {
					args = append(args, "--wait", "--output-dir", dir)
				}
				wantRequests = 3
				if receipt {
					wantRequests = 2
				}
			case "retrieve":
				args = append(args, "batch_synthetic", "--wait")
			case "wait":
				args = append(args, "batch_synthetic", "--output-dir", dir)
			}
			// The process harness bounds this test. A one-second CLI deadline
			// also measures the race detector's delay when the output helper exits.
			got := runReadableCommand(t, server, args...)
			// Compare the JSON directly. A map would discard repeated keys.
			var compact bytes.Buffer
			if got.code != 1 || json.Compact(&compact, []byte(got.stdout)) != nil || compact.String() != response || requests.Load() != wantRequests ||
				!json.Valid([]byte(got.stderr)) || !strings.Contains(got.stderr, "repeated") || strings.Contains(got.stderr, "file_private") {
				t.Fatalf("ambiguous outcome: %+v requests=%d", got, requests.Load())
			}
			if tc.route == "submit" {
				if !strings.Contains(got.stderr, "batch_synthetic") || !strings.Contains(got.stderr, "Do not repeat submit") ||
					strings.Contains(got.stderr, "Could not display") || strings.Contains(got.stderr, "Last reported status") {
					t.Fatalf("lost the recovery receipt: %s", got.stderr)
				}
			}
			if tc.route == "submit" && wait {
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
					t.Fatalf("unexpected download: %v %v", entries, err)
				}
			} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("destination created: %v", err)
			}
		})
	}
}

func TestMainBatchesWaitAmbiguousOutputModes(t *testing.T) {
	const response = `{"id":"batch_synthetic","status":"completed","status":"failed"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, response)
	}))
	defer server.Close()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"jsonl", []string{"--format", "jsonl"}, response + "\n"},
		{"raw", []string{"--format", "raw"}, response + "\n"},
		{"raw_output", []string{"--raw-output"}, `{
  "id": "batch_synthetic",
  "status": "completed",
  "status": "failed"
}
`},
		{"default", nil, ""},
		{"text", []string{"--format", "text"}, ""},
		{"transform", []string{"--format", "json", "--transform", "status"}, ""},
		{"extract", []string{"--transform", "status", "--raw-output"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"batches", "wait", "batch_synthetic", "--format-error", "json"}
			got := runReadableCommand(t, server, append(args, tc.args...)...)
			if got.code != 1 || got.stdout != tc.want || !json.Valid([]byte(got.stderr)) || !strings.Contains(got.stderr, "repeated") {
				t.Fatalf("ambiguous output: %+v", got)
			}
		})
	}
}

func TestMainBatchesWaitCombinedFailure(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("OpenAI-Project") != "proj_override" {
			t.Error("request changed method or lost the project override")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/batches/batch_synthetic":
			fmt.Fprint(w, `{"id":"batch_synthetic","status":"completed","output_file_id":null,"output_file_id":"wrong","error_file_id":"file_error","request_counts":{"total":1,"completed":1,"failed":0}}`)
		case "/files/file_error/content":
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"error":{"message":"synthetic denied","type":"unauthorized"}}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	for _, format := range []string{"json", "text"} {
		got := runReadableCommand(t, server, "--project", "proj_override", "--format", "json", "--format-error", format,
			"batches", "wait", "batch_synthetic", "--output-dir", t.TempDir())
		if got.code != 1 || !json.Valid([]byte(got.stdout)) || requests.Swap(0) != 2 {
			t.Fatalf("lost batch or retried: %+v", got)
		}
		if format == "json" {
			var api map[string]string
			if json.Unmarshal([]byte(got.stderr), &api) != nil || api["type"] != "unauthorized" || api["message"] != "synthetic denied" {
				t.Fatalf("changed API error: %s", got.stderr)
			}
		} else if !strings.Contains(got.stderr, "invalid output file ID") || !strings.Contains(got.stderr, "HTTP 403") ||
			!strings.Contains(got.stderr, "same --batch-id and project settings") || strings.Contains(got.stderr, "proj_override") {
			t.Fatalf("incomplete or unsafe recovery: %s", got.stderr)
		}
	}
}

func TestMainBatchesWaitResponseIdentity(t *testing.T) {
	for _, route := range []string{"wait", "retrieve"} {
		for _, tc := range []struct{ name, field string }{
			{"missing", ""}, {"null", `"id":null,`}, {"number", `"id":123,`},
			{"duplicate", `"id":"batch_synthetic","\u0069d":null,`},
			{"conflict_with_wrong_id", `"id":"batch_other","status":"failed",`},
			{"object", `"id":{"private":"synthetic-private"},`}, {"empty", `"id":"",`},
			{"mismatch", `"id":"batch_other",`}, {"controls", `"id":"batch_\u001b[31m\nother",`},
		} {
			for _, existing := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/existing=%v", route, tc.name, existing), func(t *testing.T) {
					directory := filepath.Join(t.TempDir(), "results")
					if existing {
						if err := os.Mkdir(directory, 0700); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(directory, "output.jsonl"), []byte("preserved"), 0600); err != nil {
							t.Fatal(err)
						}
					}
					var requests atomic.Int32
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						requests.Add(1)
						if r.URL.Path != "/batches/batch_synthetic" {
							t.Errorf("unexpected request: %s", r.URL.Path)
						}
						w.Header().Set("Content-Type", "application/json")
						body := strings.Replace(batchesWorkflowResponse("completed", batchesWorkflowCounts), `"id":"batch_synthetic",`, tc.field, 1)
						fmt.Fprint(w, body)
					}))
					defer server.Close()
					args := []string{"batches", route, "batch_synthetic", "--format", "json", "--wait-timeout", "1s"}
					if route == "wait" {
						args = append(args, "--output-dir", directory)
					} else {
						args = append(args, "--wait")
					}
					got := runReadableCommand(t, server, args...)
					if got.code != 1 || got.stdout != "" || requests.Load() != 1 {
						t.Fatalf("result=%+v requests=%d", got, requests.Load())
					}
					var diagnostic struct {
						Identity struct {
							Requested string  `json:"requested_batch_id"`
							Returned  *string `json:"returned_batch_id"`
						} `json:"batch_identity"`
					}
					if err := json.Unmarshal([]byte(got.stderr), &diagnostic); err != nil {
						t.Fatal(err)
					}
					if diagnostic.Identity.Requested != "batch_synthetic" {
						t.Fatalf("missing requested ID: %s", got.stderr)
					}
					var fields map[string]any
					if err := json.Unmarshal([]byte("{"+strings.TrimSuffix(tc.field, ",")+"}"), &fields); err != nil {
						t.Fatal(err)
					}
					returned, isString := fields["id"].(string)
					if isString && (diagnostic.Identity.Returned == nil || *diagnostic.Identity.Returned != returned) || !isString && diagnostic.Identity.Returned != nil {
						t.Fatalf("incorrect returned ID: %s", got.stderr)
					}
					if strings.Contains(got.stderr, "synthetic-private") || strings.ContainsAny(got.stderr, "\x1b") {
						t.Fatalf("unsafe diagnostic: %q", got.stderr)
					}
					if existing {
						data, err := os.ReadFile(filepath.Join(directory, "output.jsonl"))
						if err != nil || string(data) != "preserved" {
							t.Fatalf("destination changed: %q %v", data, err)
						}
						entries, err := os.ReadDir(directory)
						if err != nil || len(entries) != 1 {
							t.Fatalf("destination changed: %v %v", entries, err)
						}
					} else if _, err := os.Stat(directory); !os.IsNotExist(err) {
						t.Fatalf("destination created: %v", err)
					}
				})
			}
		}
	}
}

func TestMainBatchesWaitKeepsResultAfterDownloads(t *testing.T) {
	batch := batchesWorkflowResponse("completed", batchesWorkflowCounts)
	for _, tc := range []struct{ name, batchPrefix, filePrefix string }{
		{"indented batch", "\n", ""},
		{"different indentation", " \r\n ", "\t"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			var requests atomic.Int32
			content := tc.filePrefix + batchesWorkflowContent
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch r.URL.Path {
				case "/batches/batch_synthetic":
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprint(w, tc.batchPrefix+batch)
				case "/files/file_output/content", "/files/file_error/content":
					fmt.Fprint(w, content)
				default:
					t.Errorf("unexpected request: %s", r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			got := runReadableCommand(t, server, "batches", "wait", "batch_synthetic", "--output-dir", dir, "--format", "json")
			for _, name := range []string{"output.jsonl", "error.jsonl"} {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(data) != content {
					t.Fatalf("%s: %q %v", name, data, err)
				}
			}
			var compact bytes.Buffer
			if got.code != 0 || requests.Load() != 3 || json.Compact(&compact, []byte(got.stdout)) != nil || compact.String() != batch {
				t.Fatalf("result=%+v requests=%d", got, requests.Load())
			}
		})
	}
}
