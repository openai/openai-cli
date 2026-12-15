package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const completionFirstRow = `{"id":"chatcmpl_one","choices":[{"message":{"role":"assistant","content":"line\n太陽","tool_calls":[{"function":{"name":"demo","arguments":"{}"}}]}}],"metadata":{"run":"a & b"},"future":[9007199254740993,1.2300e+45,null]}`
const completionFirstPage = `{"object":"list","data":[` + completionFirstRow + `],"last_id":"chatcmpl_one","has_more":true}`
const completionLastPage = `{"data":[{"id":"chatcmpl_two", "choices":[]}],"has_more":false}`

func TestStoredCompletionRoutes(t *testing.T) {
	const lines = completionFirstRow + "\n" + `{"id":"chatcmpl_two","choices":[]}` + "\n"
	const receipt = "Stored completions: 2\nAll pages fetched.\n"
	path := filepath.Join(t.TempDir(), "stored completions.jsonl")
	for _, tc := range []struct {
		name           string
		command        []string
		stdout, stderr string
	}{
		{"file", []string{"chat", "completions", "export", "--output", path}, "", "Saved " + path + "\n" + receipt},
		{"stdout", []string{"chat:completions", "export", "-o", "-"}, lines, receipt},
		{"quiet", []string{"chat", "completions", "export", "-o", "-", "--quiet"}, lines, ""},
		{"list", []string{"chat", "completions", "list", "--format", "jsonl", "--max-items", "-1"}, lines, ""},
		{"projection", []string{"chat:completions", "list", "--format", "jsonl", "--transform", "id", "--raw-output"}, "chatcmpl_one\nchatcmpl_two\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/chat/completions", r.URL.Path)
				assert.Equal(t, "test-project", r.Header.Get("OpenAI-Project"))
				assert.Equal(t, "example", r.Header.Get("X-Test"))
				body, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.Empty(t, body)
				cursor, page := "start", completionFirstPage
				switch calls.Add(1) {
				case 1:
				case 2:
					cursor, page = "chatcmpl_one", completionLastPage
				default:
					t.Error("unexpected page or message request")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				assert.Equal(t, url.Values{"model": {"model-demo"}, "metadata[run]": {"a & b"}, "after": {cursor}, "order": {"desc"}, "limit": {"1"}}, r.URL.Query())
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, page)
			}))
			defer server.Close()
			args := append(tc.command, "--project", "test-project", "--header", "X-Test: example",
				"--limit", "1", "--after", "start", "--order", "desc", "--model", "model-demo", "--metadata", `{"run":"a & b"}`)
			got := runReadableCommand(t, server, args...)
			require.Equal(t, mainDispatchResult{0, tc.stdout, tc.stderr}, got)
			require.EqualValues(t, 2, calls.Load())
			if tc.name == "file" {
				data, err := os.ReadFile(path)
				require.NoError(t, err)
				require.Equal(t, lines, string(data))
				info, err := os.Stat(path)
				require.NoError(t, err)
				if runtime.GOOS != "windows" {
					require.Zero(t, info.Mode().Perm()&0o077)
				}
			}
		})
	}
}

func TestStoredCompletionEmptyAndNoOverwrite(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		assert.Equal(t, "model-demo", r.URL.Query().Get("model"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":[],"has_more":false}`)
	}))
	defer server.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "empty.jsonl")
	args := []string{"chat", "completions", "export", "--model", "model-demo", "--output", path}
	got := runReadableCommand(t, server, args...)
	require.Equal(t, mainDispatchResult{0, "", "Saved " + path + "\nStored completions: 0\nAll pages fetched.\n"}, got)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Empty(t, data)
	got = runReadableCommand(t, server, args...)
	require.Equal(t, 1, got.code)
	require.Contains(t, got.stderr, "already exists")
	require.EqualValues(t, 1, calls.Load())
}

func TestStoredCompletionListLimits(t *testing.T) {
	for _, limit := range []string{"0", "1"} {
		t.Run(limit, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if calls.Add(1) == 1 {
					_, _ = io.WriteString(w, completionFirstPage)
				} else {
					w.WriteHeader(http.StatusForbidden)
				}
			}))
			defer server.Close()
			got := runReadableCommand(t, server, "chat", "completions", "list", "--max-items", limit, "--format", "jsonl")
			want := ""
			if limit == "1" {
				want = completionFirstRow + "\n"
			}
			require.Equal(t, mainDispatchResult{0, want, ""}, got)
			require.LessOrEqual(t, calls.Load(), int32(1))
		})
	}
}

func TestStoredCompletionInvalidFiltersAndModes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("invalid export started a request")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	for _, flags := range [][]string{
		{"--query", "x"}, {"--start-date", "2026-01-01"}, {"--tool", ""},
		{"--from", ""}, {"--to", "2023-02-29"}, {"--from", "2024-01-01", "--to", "2024-01-01"},
		{"--from", "2024-01-02", "--to", "2024-01-01"}, {"--input-contains", " "}, {"--output-contains", ""},
		{"--search", "text"}, {"--tool-call", "arg"}, {"--tool-call-contains", ""},
		{"--input-contains", "one", "--input-contains", "two"}, {"--tool-call-contains", "one", "--tool-call-contains", "two"},
		{"--has-tool-calls", "--no-tool-calls"}, {"--no-tool-calls", "--has-tool-calls"},
		{"--no-tool-calls", "--no-tool-calls"}, {"--has-tool-calls=false", "--no-tool-calls"},
		{"--tool", "demo", "--has-tool-calls=false"}, {"--has-tool-calls=false", "--tool-call-contains", "foo"},
		{"--no-tool-calls", "--tool", "demo"}, {"--tool-call-contains", "foo", "--no-tool-calls"},
		{"--max-items", "1"}, {"--transform", "id"}, {"--raw-output"}, {"--format", "raw"},
		{"--metadata", `{"run":[]}`}, {"--metadata", `{"run":null}`},
		{"--metadata", `{"team":"a"}`, "--metadata", `{"run":"b"}`},
	} {
		got := runReadableCommand(t, server, append([]string{"chat", "completions", "export", "-o", "-"}, flags...)...)
		require.Equal(t, 1, got.code, "%v", flags)
		require.Empty(t, got.stdout)
	}
	for _, input := range []string{
		`{"query":"private"}`, `{"model":"model-demo","tool":"private"}`, "start_date: private", `["private"]`,
		`{"metadata":{"run":{}}}`, `{"metadata":{"run":["private"]}}`,
	} {
		got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=sk-test"},
			shellFileInput(t, []byte(input)), "openai", "chat:completions", "export", "--output", "-")
		require.Equal(t, 1, got.code)
		require.Empty(t, got.stdout)
		require.NotContains(t, got.stderr, "private")
	}
}

func TestStoredCompletionReusedCursor(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(map[bool]string{true: "repeated final record", false: "repeated continuation"}[terminal], func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				index := int(calls.Add(1)) - 1
				ids := []string{"A", "B", "C", "B", "D"}
				if index >= len(ids) {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				more := "true"
				if index == 4 || index == 3 && terminal {
					more = "false"
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"data":[{"id":"`+ids[index]+`"}],"has_more":`+more+`}`)
			}))
			defer server.Close()
			got := runReadableCommand(t, server, "chat", "completions", "export", "--output", "-")
			require.EqualValues(t, 4, calls.Load(), "%+v", got)
			if terminal {
				require.Zero(t, got.code)
				require.Contains(t, got.stderr, "Stored completions: 4")
			} else {
				require.Equal(t, 1, got.code)
				require.Contains(t, got.stderr, "Complete records written: 3.")
			}
		})
	}
}

func TestStoredCompletionResolvedStartingCursor(t *testing.T) {
	for _, op := range []string{"export", "list"} {
		t.Run(op, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch calls.Add(1) {
				case 1:
					assert.Equal(t, "chatcmpl_one", r.URL.Query().Get("after"))
					http.Redirect(w, r, "/alias?continuation=chatcmpl_one", http.StatusTemporaryRedirect)
				case 2:
					assert.Equal(t, "/alias", r.URL.Path)
					_, _ = io.WriteString(w, completionFirstPage)
				default:
					_, _ = io.WriteString(w, completionLastPage)
				}
			}))
			defer server.Close()
			args := []string{"openai", "chat", "completions", op, "--after", "@-", "--format", "jsonl"}
			if op == "export" {
				args = append(args, "--output", "-")
			}
			got := runMainDispatchWithStdin(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=sk-test"},
				shellFileInput(t, []byte("chatcmpl_one")), args...)
			require.Equal(t, 1, got.code, "%+v", got)
			require.Empty(t, got.stdout)
			require.EqualValues(t, 2, calls.Load())
		})
	}
}

func TestStoredCompletionLatePageFailure(t *testing.T) {
	const cause = `{"message":"private","type":"permission_error","code":"permission_denied","param":null}`
	for _, failure := range []string{"API", "missing data", "wrong media type", "cycle"} {
		for _, destination := range []string{"file", "stdout", "list"} {
			t.Run(failure+"/"+destination, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					switch calls.Add(1) {
					case 1:
						_, _ = io.WriteString(w, completionFirstPage)
						return
					case 2:
					default:
						t.Error("retried a failed page")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					switch failure {
					case "API":
						w.WriteHeader(http.StatusForbidden)
						_, _ = io.WriteString(w, `{"error":`+cause+`}`)
					case "missing data":
						_, _ = io.WriteString(w, `{"object":"list","has_more":false}`)
					case "wrong media type":
						w.Header().Set("Content-Type", "text/plain")
						_, _ = io.WriteString(w, completionLastPage)
					case "cycle":
						_, _ = io.WriteString(w, completionFirstPage)
					}
				}))
				defer server.Close()
				dir := t.TempDir()
				args := []string{"chat", "completions", "export", "-o", "-"}
				want := completionFirstRow + "\n"
				switch destination {
				case "file":
					args[4], want = filepath.Join(dir, "failed.jsonl"), ""
				case "list":
					args = []string{"chat", "completions", "list", "--format", "jsonl", "--max-items", "-1"}
				}
				got := runReadableCommand(t, server, args...)
				require.Equal(t, 1, got.code, "%+v", got)
				require.EqualValues(t, 2, calls.Load())
				require.Equal(t, want, got.stdout)
				require.NotContains(t, got.stderr, "All pages fetched.")
				if destination == "list" && failure == "API" {
					require.JSONEq(t, cause, got.stderr)
				} else {
					require.NotContains(t, got.stderr, "private")
				}
				if destination == "stdout" {
					require.Contains(t, got.stderr, "Complete records written: 1.")
				}
				entries, err := os.ReadDir(dir)
				require.NoError(t, err)
				require.Empty(t, entries)
			})
		}
	}
}

func TestChatCompletionStoreHelp(t *testing.T) {
	for _, route := range []string{"chat completions", "chat:completions"} {
		got := runMainDispatch(t, "bash", strings.Fields("openai help --all "+route+" create")...)
		require.Zero(t, got.code, "%+v", got)
		_, rest, found := strings.Cut(got.stdout, "--store=BOOLEAN")
		require.True(t, found)
		usage, _, _ := strings.Cut(rest, "\n\n")
		usage = strings.Join(strings.Fields(usage), " ")
		require.Contains(t, usage, "API call logging setting")
		require.Contains(t, usage, "--store=false")
		require.NotContains(t, usage, "Default: false")
	}
}

func TestStoredCompletionHelp(t *testing.T) {
	for _, route := range []string{"chat completions", "chat:completions"} {
		short := runMainDispatch(t, "bash", strings.Fields("openai "+route+" export --help")...)
		require.Zero(t, short.code, "%+v", short)
		require.Empty(t, short.stderr)
		overview := strings.Join(strings.Fields(short.stdout), " ")
		require.Contains(t, overview, "all replies in each matching record")
		require.Contains(t, overview, "stored by default")
		require.Contains(t, overview, "Input messages stay separate.")
		common := helpSection(short.stdout, "COMMON FLAGS", "SEARCH FILTERS")
		require.Contains(t, common, "--output, -o")
		require.Contains(t, common, "--metadata")
		filters := helpSection(short.stdout, "SEARCH FILTERS", "ALL FLAGS")
		require.Contains(t, filters, "Only completions with tool calls.")
		require.Contains(t, filters, "Only completions without tool calls.")
		var names []string
		for _, line := range strings.Split(filters, "\n") {
			if label := strings.TrimSpace(line); strings.HasPrefix(label, "--") {
				names = append(names, strings.Fields(label)[0])
			}
		}
		require.Equal(t, []string{"--from", "--to", "--input-contains", "--output-contains",
			"--tool", "--tool-call-contains", "--has-tool-calls", "--no-tool-calls"}, names)
		require.Contains(t, short.stdout, "openai help --all "+route+" export")

		got := runMainDispatch(t, "bash", strings.Fields("openai help --all "+route+" export")...)
		require.Zero(t, got.code, "%+v", got)
		require.Contains(t, strings.Join(strings.Fields(got.stdout), " "), "stored with store=true or by default")
		for _, flag := range []string{"--output=PATH", "--model", "--metadata=JSON", "--order", "--limit", "--after", "store=true"} {
			require.Contains(t, got.stdout, flag)
		}
		for _, flag := range []string{"--from", "--to", "--input-contains", "--output-contains", "--tool=", "--tool-call-contains=", "--has-tool-calls=false", "--no-tool-calls"} {
			require.Contains(t, got.stdout, flag)
		}
		require.NotContains(t, got.stdout, "--search")
		require.NotContains(t, got.stdout, "--tool-call=")
		require.NotContains(t, got.stdout, "--max-items")
	}
}

func TestStoredCompletionClosedDebugPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix pipe behavior")
	}
	// Close the only reader during the second request. SIGPIPE would prevent
	// the export from finishing the file or cleaning up the private stage.
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	defer reader.Close()
	defer writer.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("after") == "" {
			_, _ = io.WriteString(w, completionFirstPage)
			return
		}
		assert.NoError(t, reader.Close())
		_, _ = io.WriteString(w, completionLastPage)
	}))
	defer server.Close()
	binary, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "result.jsonl")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestMainDispatchProcess$", "--", "openai",
		"chat", "completions", "export", "--debug", "-o", path)
	child.Env = []string{"OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=sk-test"}
	child.Stderr = writer
	require.Error(t, child.Run())
	require.NoError(t, ctx.Err())
	require.Equal(t, 1, child.ProcessState.ExitCode(), "receipt failure must remain observable")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, completionFirstRow+"\n"+`{"id":"chatcmpl_two","choices":[]}`+"\n", string(data))
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestStoredCompletionInterruption(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows requires native pipe and signal checks")
	}
	for _, mode := range []string{"interrupt file", "interrupt input lookup", "closed stdout"} {
		t.Run(mode, func(t *testing.T) {
			ready, release, stopped := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch calls.Add(1) {
				case 1:
					_, _ = io.WriteString(w, completionFirstPage)
				case 2:
					if mode == "interrupt input lookup" {
						assert.Equal(t, "/chat/completions/chatcmpl_one/messages", r.URL.Path)
					}
					close(ready)
					select {
					case <-r.Context().Done():
						close(stopped)
					case <-release:
						_, _ = io.WriteString(w, completionLastPage)
					}
				default:
					t.Error("unexpected extra page")
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			defer server.Close()
			dir := t.TempDir()
			path, want := filepath.Join(dir, "result.jsonl"), 130
			if mode == "closed stdout" {
				path, want = "-", 1
			}
			args := []string{"chat", "completions", "export", "-o", path}
			if mode == "interrupt input lookup" {
				args = append(args, "--input-contains", "text")
			}
			child, stdout, stderr, ctx := startStreamingTextCommand(t, server, args...)
			if path == "-" {
				readStreamingTextPrefix(t, ctx, stdout, completionFirstRow+"\n")
				require.NoError(t, stdout.Close())
				close(release)
			} else {
				select {
				case <-ready:
				case <-ctx.Done():
					t.Fatal("export did not request page two")
				}
				require.NoError(t, child.Process.Signal(os.Interrupt))
				select {
				case <-stopped:
				case <-ctx.Done():
					t.Fatal("interrupted export left the request open")
				}
			}
			require.Error(t, child.Wait())
			require.NoError(t, ctx.Err())
			require.Equal(t, want, child.ProcessState.ExitCode(), stderr.String())
			require.NotContains(t, stderr.String(), "All pages fetched.")
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Empty(t, entries)
		})
	}
}
