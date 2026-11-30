package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainJSONNumberPrecision(t *testing.T) {
	const schema = `{"type":"object","properties":{"value":{"const":9007199254740993.0,"enum":[9007199254740993e0,18446744073709551617,1e400,1e-400,-0,0.12345678901234567890123456789]}}}`
	const tool = `{"type":"function","name":"synthetic","parameters":` + schema + `}`
	const document = `{"model":"synthetic","input":"\\@literal","tools":[` + tool + `]}`
	for _, mode := range []string{"implicit", "request-stdin", "request-file", "flag"} {
		for _, untrusted := range []string{"false", "true"} {
			t.Run(mode+"/untrusted="+untrusted, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
				stdin := shellFileInput(t, []byte("\ufeff"+document))
				args := []string{"responses", "create"}
				switch mode {
				case "request-stdin":
					args = append(args, "--request-file", "-")
				case "request-file":
					path := filepath.Join(t.TempDir(), "request.json")
					require.NoError(t, os.WriteFile(path, []byte("\ufeff"+document), 0600))
					args = append(args, "--request-file", path)
				case "flag":
					stdin = shellFileInput(t, nil)
					args = append(args, "--model", "synthetic", "--tool", tool)
				}
				got := runShellFileCommand(t, server, stdin, []string{"OPENAI_UNTRUSTED_STDIN=" + untrusted}, args...)
				require.Equal(t, 0, got.code, got.stderr)
				body := globalFlagsOneRequest(t, requests).body
				decoder := json.NewDecoder(bytes.NewReader(body))
				decoder.UseNumber()
				var object map[string]any
				require.NoError(t, decoder.Decode(&object))
				if mode != "flag" {
					wantInput := "@literal"
					if untrusted == "true" {
						wantInput = `\@literal`
					}
					require.Equal(t, wantInput, object["input"])
				}
				tools := object["tools"].([]any)
				parameters := tools[0].(map[string]any)["parameters"].(map[string]any)
				value := parameters["properties"].(map[string]any)["value"].(map[string]any)
				require.Equal(t, json.Number("9007199254740993.0"), value["const"])
				require.Equal(t, []any{json.Number("9007199254740993e0"), json.Number("18446744073709551617"), json.Number("1e400"), json.Number("1e-400"), json.Number("-0"), json.Number("0.12345678901234567890123456789")}, value["enum"])
			})
		}
	}
}

func TestMainLargeJSONRequestNumbers(t *testing.T) {
	// This synthetic size probes released large-body behavior; it is not an API limit.
	// Keep these cases sequential to bound peak memory.
	padding := strings.Repeat("x", (32<<20)+1)
	for _, command := range [][]string{{"responses", "create"}, {"chat", "completions", "create"}, {"embeddings", "create"}} {
		t.Run(strings.Join(command, "/"), func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{}`)
			document := `{"model":"synthetic","input":"synthetic","messages":[{"role":"user","content":"synthetic"}],"padding":"` + padding + `","schema":{"const":9007199254740993.0}}`
			stdin := shellFileInput(t, []byte(document))
			got := runShellFileCommand(t, server, stdin, nil, command...)
			require.Equal(t, 0, got.code, got.stderr)
			decoder := json.NewDecoder(bytes.NewReader(globalFlagsOneRequest(t, requests).body))
			decoder.UseNumber()
			var body map[string]any
			require.NoError(t, decoder.Decode(&body))
			require.True(t, padding == body["padding"], "large request text changed")
			require.Equal(t, json.Number("9007199254740993.0"), body["schema"].(map[string]any)["const"])
		})
	}
}

func TestMainJSONIntegralQuery(t *testing.T) {
	for _, number := range []string{"1e0", "1.0", "10e-1", "9007199254740993.0"} {
		t.Run(number, func(t *testing.T) {
			queries := make(chan string, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				queries <- r.URL.Query().Get("limit")
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
			}))
			defer server.Close()
			stdin := shellFileInput(t, []byte(`{"limit":`+number+`}`))
			got := runShellFileCommand(t, server, stdin, nil, "files", "list")
			require.Equal(t, 0, got.code, got.stderr)
			want := "1"
			if number == "9007199254740993.0" {
				want = "9007199254740993"
			}
			select {
			case query := <-queries:
				require.Equal(t, want, query)
			default:
				t.Fatal("no request sent")
			}
		})
	}
}

func TestMainJSONNestedIntegralBody(t *testing.T) {
	for _, number := range []string{"3600.0", "36e2"} {
		for _, mode := range []string{"false", "true"} {
			t.Run(number+"/"+mode, func(t *testing.T) {
				server, requests := globalFlagsServer(t, `{"id":"batch_synthetic","object":"batch","status":"validating"}`)
				stdin := shellFileInput(t, []byte(`{"input_file_id":"file_synthetic","endpoint":"/v1/responses","completion_window":"24h","output_expires_after":{"anchor":"created_at","seconds":`+number+`},"schema":{"const":9007199254740993.0}}`))
				args := []string{"batches", "create"}

				got := runShellFileCommand(t, server, stdin, []string{"OPENAI_UNTRUSTED_STDIN=" + mode}, args...)
				require.Equal(t, 0, got.code, got.stderr)
				req := globalFlagsOneRequest(t, requests)
				require.Equal(t, "/batches", req.path)
				decoder := json.NewDecoder(bytes.NewReader(req.body))
				decoder.UseNumber()
				var body map[string]any
				require.NoError(t, decoder.Decode(&body))
				require.Equal(t, json.Number("3600"), body["output_expires_after"].(map[string]any)["seconds"])
				require.Equal(t, json.Number("9007199254740993.0"), body["schema"].(map[string]any)["const"])
			})
		}
	}
}
