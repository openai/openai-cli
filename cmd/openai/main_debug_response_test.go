package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestMainDebugReflectedResponseValues(t *testing.T) {
	const key = "sk-Synthetic-Reflected"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models/"+key {
			t.Error("debug redaction changed the request path")
		}
		const signed = "https://example.invalid/?sig=private-signature"
		w.Header().Set("Content-Type", `application/json; note="`+signed+`"`)
		w.Header().Add("Content-Type", "application/"+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		w.Header().Add("Content-Type", "application/"+r.Header.Get("X-Private"))
		w.Header().Set("X-Request-ID", strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		w.Header().Add("X-Request-ID", r.Header.Get("X-Private"))
		w.Header().Set("Retry-After", signed)
		w.Header().Set("Date", signed)
		io.WriteString(w, `{"id":"model_test","object":"model"}`)
	}))
	defer server.Close()
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=" + key,
		"OPENAI_CUSTOM_HEADERS=X-Private: private-header-reflection"}
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--debug", "--debug-body", "models", "retrieve", key)
	if got.code != 0 || !strings.Contains(got.stdout, "model_test") ||
		!strings.Contains(got.stderr, "GET /REDACTED HTTP/1.1") || !strings.Contains(got.stderr, "Response Content:") {
		t.Fatal("expected successful model retrieval with HTTP diagnostics")
	}
	for _, private := range []string{"private-signature", "sk-synthetic-reflected", "private-header-reflection"} {
		if strings.Contains(strings.ToLower(got.stderr), private) {
			t.Error("debug output disclosed a private path or response value")
		}
	}
}

func TestMainDebugHeaderPathAndResponseLength(t *testing.T) {
	const marker = "synthetic-private-header"
	const body = `{"id":"fixture","object":"model"}`
	length := strconv.Itoa(len(body))
	const first = "X-Private: " + marker
	const last = "X-Private: replacement"
	for _, tc := range []struct {
		name, key, sent string
		env, flags      []string
	}{
		{"environment", length, marker, []string{"OPENAI_CUSTOM_HEADERS=" + first}, nil},
		{"flag", "ordinary-key", marker, nil, []string{"--header", first}},
		{"repeated flag", length, "replacement", nil, []string{"--header", first, "--header", last}},
		{"repeated environment", length, "replacement", []string{"OPENAI_CUSTOM_HEADERS=" + first + "\n" + last}, nil},
		{"flag overrides environment", length, "replacement", []string{"OPENAI_CUSTOM_HEADERS=" + first}, []string{"--header", last}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/models/"+marker || r.Header.Get("X-Private") != tc.sent {
					t.Error("debugging changed the outgoing path or custom header")
				}
				if r.Header.Get("OpenAI-Project") != marker || r.Header.Get("OpenAI-Organization") != marker {
					t.Error("debugging changed the project or organization")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Content-Length", length)
				io.WriteString(w, body)
			}))
			defer server.Close()
			env := append(tc.env, "OPENAI_BASE_URL="+server.URL, "OPENAI_API_KEY="+tc.key)
			args := append([]string{"openai", "--debug", "--project", marker, "--organization", marker}, tc.flags...)
			got := runMainDispatchWithEnv(t, "bash", env, append(args, "models", "retrieve", marker)...)
			if got.code != 0 || !strings.Contains(got.stdout, "fixture") || !strings.Contains(got.stderr, "Response Content:") {
				t.Fatal("expected a complete model response and HTTP diagnostics")
			}
			if strings.Contains(got.stderr, marker) || strings.Contains(got.stderr, tc.sent) ||
				!strings.Contains(got.stderr, "GET /REDACTED HTTP/1.1") {
				t.Error("expected the custom header value to stay hidden in the path and context headers")
			}
			if strings.Contains(got.stderr, "Content-Length: "+length) != (tc.key != length) {
				t.Error("expected only the unrelated response length to appear in the dump")
			}
		})
	}
}

func TestMainDebugEscapedRequestPath(t *testing.T) {
	for _, tc := range []struct{ segment, private, want string }{
		{"synthetic%41secret", "synthetic%41secret", "/REDACTED"},
		{"synthetic%41secret", "syntheticAsecret", "/REDACTED"},
		{"synthetic%20value", "synthetic%20value", "/REDACTED"},
		{"%C2%A0secret", "\u00a0secret", "/REDACTED"},
		{"short%E2%80%83", "short\u2003", "/REDACTED"},
		{"key%C2%A0", "key\u00a0", "/REDACTED"},
		{"secret", "\u00a0secret", "/REDACTED"},
		{"secret-extra", "\u00a0secret", "/v1/secret-extra/models/fixture"},
		{"abc/def", "abc/def", "/REDACTED"},
		{"ab%2Fcd", "ab/cd", "/REDACTED"},
		{"alpha", "/alpha", "/REDACTED"},
		{"alpha", "alpha/", "/REDACTED"},
		{"alpha", "/alpha/", "/REDACTED"},
		{"alphabet", "/alpha", "/v1/alphabet/models/fixture"},
		{"unrelated", "lated/", "/v1/unrelated/models/fixture"},
		{"abc/definitely", "abc/def", "/v1/abc/definitely/models/fixture"},
		{"ordinary%20path", "unrelated", "/v1/ordinary%20path/models/fixture"},
	} {
		t.Run(tc.private, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.EscapedPath() != "/v1/"+tc.segment+"/models/fixture" || r.Header.Get("X-Private") != tc.private {
					t.Error("debugging changed the outgoing path or private header")
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"fixture","object":"model"}`)
			}))
			defer server.Close()
			env := []string{"OPENAI_BASE_URL=" + server.URL + "/v1/" + tc.segment + "/", "OPENAI_API_KEY=synthetic-key"}
			got := runMainDispatchWithEnv(t, "bash", env, "openai", "--debug", "--header", "X-Private: "+tc.private,
				"models", "retrieve", "fixture")
			line := "GET " + tc.want + " HTTP/1.1"
			if got.code != 0 || !strings.Contains(got.stdout, "fixture") || !strings.Contains(got.stderr, line) ||
				strings.Contains(strings.Replace(got.stderr, line, "", 1), tc.private) {
				t.Error("expected a successful lookup with only the safe request path in diagnostics")
			}
		})
	}
}

func TestMainDebugBasicCredentialWhitespace(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(" user : key "))
	for _, tc := range []struct{ segment, want string }{
		{" user ", "/REDACTED"},
		{" key ", "/REDACTED"},
		{"key", "/REDACTED"},
		{"monkey", "/v1/monkey/models"},
	} {
		t.Run(url.PathEscape(tc.segment), func(t *testing.T) {
			endpoint := server.URL + "/v1/" + url.PathEscape(tc.segment) + "/"
			got := runMainDispatchWithEnv(t, "bash", globalFlagsEnv(server), "openai", "--debug",
				"--base-url", endpoint, "--header", "Authorization: "+auth, "models", "list")
			if got.code != 0 || !strings.Contains(got.stdout, "model_synthetic") {
				t.Fatal("expected a successful model listing")
			}
			req := globalFlagsOneRequest(t, requests)
			if req.path != "/v1/"+tc.segment+"/models" || req.header.Get("Authorization") != auth {
				t.Error("debugging changed the outgoing path or authorization")
			}
			if !strings.Contains(got.stderr, "GET "+tc.want+" HTTP/1.1") || strings.Contains(got.stderr, auth) {
				t.Error("unexpected path or authorization in debug output")
			}
		})
	}
}

func TestMainDebugPaddedContextHeaders(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	env := globalFlagsEnv(server, "OPENAI_ORG_ID=\tmarker ")
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--debug", "--project", " marker\t",
		"--header", "X-Private: marker", "models", "list")
	if got.code != 0 || !strings.Contains(got.stdout, "model_synthetic") {
		t.Fatal("expected a successful model listing")
	}
	header := globalFlagsOneRequest(t, requests).header
	for _, name := range []string{"Openai-Project", "Openai-Organization", "X-Private"} {
		if header.Get(name) != "marker" {
			t.Errorf("debugging changed the outgoing %s header", name)
		}
		if !strings.Contains(got.stderr, name+": <REDACTED>") || strings.Contains(got.stderr, name+": marker") {
			t.Errorf("expected the diagnostic copy of %s to hide the private value", name)
		}
	}
}

func TestMainDebugInvalidContextHeaders(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	env := globalFlagsEnv(server, "OPENAI_ORG_ID=marker\r")
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "--debug", "--project", "\nmarker",
		"--header", "X-Private: marker", "models", "list")
	if got.code != 1 || got.stdout != "" || len(requests) != 0 {
		t.Fatal("expected local failure without sending malformed context headers")
	}
	for _, name := range []string{"Openai-Project", "Openai-Organization"} {
		if strings.Contains(got.stderr, name+": marker") {
			t.Errorf("diagnostics exposed the invalid %s header", name)
		}
		if !strings.Contains(got.stderr, name+": <REDACTED>") {
			t.Errorf("missing redaction for the invalid %s header", name)
		}
	}
}

func TestMainDebugProfileHeaderOverlap(t *testing.T) {
	server, requests := globalFlagsServer(t, globalFlagsPage)
	env := append(profileProcessEnvironment(t.TempDir()), globalFlagsEnv(server)...)
	run := func(args ...string) mainDispatchResult {
		t.Helper()
		got := runMainDispatchWithEnv(t, "bash", env, append([]string{"openai"}, args...)...)
		if got.code != 0 {
			t.Fatal("expected successful profile setup and model lookup")
		}
		return got
	}
	run("profile", "create", "work")
	run("profile", "set", "work", "--organization=org_work", "--project=proj_work")
	for _, tc := range []struct{ private, visible string }{{"proj_work", "org_work"}, {"org_work", "proj_work"}} {
		got := run("--profile=work", "--debug", "--header", "X-Private: "+tc.private, "models", "list")
		header := globalFlagsOneRequest(t, requests).header
		if header.Get("OpenAI-Project") != "proj_work" || header.Get("OpenAI-Organization") != "org_work" ||
			header.Get("X-Private") != tc.private {
			t.Error("debugging changed the selected profile or the custom header")
		}
		if strings.Contains(got.stderr, tc.private) || !strings.Contains(got.stderr, tc.visible) {
			t.Error("expected only the unrelated profile value to remain visible")
		}
	}
}

func TestMainDebugShortCredentialBoundaries(t *testing.T) {
	const date = "Tue, 15 Nov 1994 08:12:31 GMT"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Date", date)
		w.Header().Set("Retry-After", "12")
		io.WriteString(w, `{"id":"fixture","object":"model"}`)
	}))
	defer server.Close()
	env := []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_API_KEY=a", "OPENAI_ADMIN_KEY=test"}
	for _, model := range []string{"synthetic-test", "test"} {
		t.Run(model, func(t *testing.T) {
			got := runMainDispatchWithEnv(t, "bash", env, "openai", "--debug",
				"--project", "proj_2", "--organization", "org_2", "--header", "Cookie: enabled=1",
				"--header", "X-Gateway-Flag: 2", "models", "retrieve", model)
			if got.code != 0 || !strings.Contains(got.stdout, "fixture") {
				t.Fatal("expected a successful model retrieval")
			}
			path := "/models/" + model
			if model == "test" {
				path = "/REDACTED"
			}
			for _, want := range []string{"GET " + path + " HTTP/1.1", "Content-Type: application/json", "Date: " + date,
				"Retry-After: 12", "Openai-Project: proj_2", "Openai-Organization: org_2"} {
				if !strings.Contains(got.stderr, want) {
					t.Errorf("missing diagnostic %q", want)
				}
			}
		})
	}
}

func TestMainDebugResponseHeaderPolicy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Configured"); got != "synthetic-request-value" {
			t.Errorf("request X-Configured = %q, want synthetic-request-value", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Request-ID", "synthetic-request-id")
		w.Header().Add("X-Gateway", "synthetic-response-first")
		w.Header().Add("X-Gateway", "synthetic-response-second")
		w.Header().Set("X-Configured", "synthetic-configured-response")
		if _, err := io.WriteString(w, `{"id":"test-model","object":"model","created":0,"owned_by":"test"}`); err != nil {
			t.Errorf("write response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_CUSTOM_HEADERS=X-Configured: synthetic-request-value"},
		"openai", "--base-url", server.URL, "--api-key", "sk-test", "--debug", "models", "retrieve", "--model", "test-model")
	if got.code != 0 || !strings.Contains(got.stdout, "test-model") {
		t.Fatalf("main debug request = %+v, want exit 0 and model output", got)
	}
	for _, value := range []string{"synthetic-request-value", "synthetic-response-first", "synthetic-response-second", "synthetic-configured-response"} {
		if strings.Contains(got.stdout+got.stderr, value) {
			t.Errorf("main debug output contains %q, want redacted value", value)
		}
	}
	for _, value := range []string{"X-Gateway: <REDACTED>", "X-Request-Id: synthetic-request-id", "Content-Type: application/json"} {
		if !strings.Contains(got.stderr, value) {
			t.Errorf("main debug output missing %q", value)
		}
	}
}

func TestMainDebugModeledRequestHeader(t *testing.T) {
	const marker = "synthetic-duplicate-marker"
	for _, tc := range []struct {
		name, input string
		flags       []string
	}{
		{"flag", "", []string{"--beta", marker}},
		{"document", `{"openai-beta":"` + marker + `"}`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
			env := globalFlagsEnv(server, "OPENAI_ADMIN_KEY="+marker)
			args := append([]string{"openai", "--debug", "beta", "responses", "create", "--input", "hello"}, tc.flags...)
			got := runMainDispatchWithStdin(t, "bash", env, shellFileInput(t, []byte(tc.input)), args...)
			if got.code != 0 || !strings.Contains(got.stdout, "resp_synthetic") {
				t.Fatal("expected a successful synthetic response")
			}
			if globalFlagsOneRequest(t, requests).header.Get("OpenAI-Beta") != marker {
				t.Fatal("debugging changed the modeled header")
			}
			if strings.Contains(got.stderr, marker) || !strings.Contains(got.stderr, "Openai-Beta: <REDACTED>") {
				t.Error("expected the repeated marker to be masked on the diagnostic copy")
			}
		})
	}
}

func TestMainDebugModeledRequestHeaderControls(t *testing.T) {
	for _, tc := range []struct {
		name, input, wire string
	}{
		{"bidi", `{"openai-beta":"\u202eprobe"}`, "\u202eprobe"},
		{"escape", `{"openai-beta":"\u001b[31mprobe"}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, requests := globalFlagsServer(t, `{"id":"resp_synthetic","object":"response","output":[]}`)
			env := globalFlagsEnv(server, "OPENAI_UNTRUSTED_STDIN=1")
			got := runMainDispatchWithStdin(t, "bash", env, shellFileInput(t, []byte(tc.input)), "openai", "--debug", "beta", "responses", "create", "--input", "hello")
			if tc.wire == "" {
				if got.code == 0 || len(requests) != 0 {
					t.Fatal("expected the transport to reject the invalid header")
				}
			} else if got.code != 0 || globalFlagsOneRequest(t, requests).header.Get("OpenAI-Beta") != tc.wire {
				t.Fatal("debugging changed the modeled header")
			}
			if strings.ContainsAny(got.stderr, "\x1b\u202e") || strings.Contains(got.stderr, "probe") || !strings.Contains(got.stderr, "Openai-Beta: <REDACTED>") {
				t.Error("expected the unsafe header to be masked on the diagnostic copy")
			}
		})
	}
}
