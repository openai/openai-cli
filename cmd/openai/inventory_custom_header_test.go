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

func TestInventorySuppressesReflectedCustomHeader(t *testing.T) {
	const secret = "synthetic-private-token-982"
	for _, tc := range []struct {
		name string
		args []string
		env  []string
	}{
		{"literal", []string{"--header", "X-Private-Token: " + secret}, nil},
		{"inherited", nil, []string{"OPENAI_CUSTOM_HEADERS=X-Private-Token: " + secret}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Header.Get("X-Private-Token") != secret {
					t.Error("synthetic custom header was not received")
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"file_`+secret+`","object":"file"}],"has_more":false}`)
			}))
			defer server.Close()
			env := append(inventoryScopeEnv(server), tc.env...)
			args := append([]string{"openai"}, tc.args...)
			args = append(args, "inventory", "export", "--project-id", "proj_scope", "--family", "files")
			result := runMainDispatchWithEnv(t, "bash", env, args...)
			if strings.Contains(result.stdout+result.stderr, secret) {
				t.Error("custom header value reached output")
			}
			if result.code == 0 || calls.Load() != 1 {
				t.Fatalf("expected incomplete result after one request: exit=%d calls=%d", result.code, calls.Load())
			}
			var report struct {
				Complete bool `json:"complete"`
			}
			if json.Unmarshal([]byte(result.stdout), &report) != nil || report.Complete {
				t.Fatal("expected parseable incomplete report")
			}
			assertInventoryScopeNoCredentials(t, result)
		})
	}
}

func TestInventoryRejectsHeaderValueAsProject(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
	}))
	defer server.Close()
	result := runMainDispatchWithEnv(t, "bash", inventoryScopeEnv(server),
		"openai", "--header", "X-Private: proj_scope", "inventory", "export",
		"--project-id", "proj_scope", "--family", "files")
	if result.code == 0 || calls.Load() != 0 {
		t.Fatalf("expected rejection before request: exit=%d calls=%d", result.code, calls.Load())
	}
	if strings.Contains(result.stdout+result.stderr, "proj_scope") {
		t.Fatal("private header value reached output")
	}
	assertInventoryScopeNoCredentials(t, result)
}

func TestInventoryProtectsOverriddenHeaderValue(t *testing.T) {
	const secret = "synthetic-overridden-private-982"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Header.Get("X-Private-Token") != "benign" {
			t.Error("literal header did not win")
		}
		_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"file_`+secret+`","object":"file"}],"has_more":false}`)
	}))
	defer server.Close()
	env := append(inventoryScopeEnv(server), "OPENAI_CUSTOM_HEADERS=X-Private-Token: "+secret)
	result := runMainDispatchWithEnv(t, "bash", env, "openai",
		"--header", "X-Private-Token: benign", "inventory", "export",
		"--project-id", "proj_scope", "--family", "files")
	if result.code == 0 || calls.Load() != 1 || strings.Contains(result.stdout+result.stderr, secret) {
		t.Fatalf("expected one incomplete read without reflection: exit=%d calls=%d", result.code, calls.Load())
	}
	var report struct {
		Complete bool `json:"complete"`
	}
	if json.Unmarshal([]byte(result.stdout), &report) != nil || report.Complete {
		t.Fatal("expected parseable incomplete report")
	}
	assertInventoryScopeNoCredentials(t, result)
}

func TestInventoryCustomHeaderCountBound(t *testing.T) {
	for _, count := range []int{128, 129} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"file_1","object":"file"}],"has_more":false}`)
			}))
			defer server.Close()
			env := append(inventoryScopeEnv(server), "OPENAI_CUSTOM_HEADERS="+strings.Repeat("X-Bound: q\n", count))
			result := runMainDispatchWithEnv(t, "bash", env, "openai", "--format-error", "json",
				"inventory", "export", "--project-id", "proj_scope", "--family", "files")
			if count == 128 {
				if result.code != 0 || calls.Load() != 1 || !json.Valid([]byte(result.stdout)) {
					t.Fatalf("boundary read failed: exit=%d calls=%d", result.code, calls.Load())
				}
			} else if result.code == 0 || calls.Load() != 0 || result.stdout != "" || !json.Valid([]byte(result.stderr)) {
				t.Fatalf("expected JSON rejection before request: exit=%d calls=%d", result.code, calls.Load())
			}
			assertInventoryScopeNoCredentials(t, result)
		})
	}
}

func TestInventoryCustomHeaderBytesBound(t *testing.T) {
	for _, size := range []int{32768, 32769} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"object":"list","data":[{"id":"file_1","object":"file"}],"has_more":false}`)
			}))
			defer server.Close()
			literal := "X-B: z"
			inherited := "X-A: " + strings.Repeat("q", size-len("X-A: ")-len(literal))
			env := append(inventoryScopeEnv(server), "OPENAI_CUSTOM_HEADERS="+inherited)
			result := runMainDispatchWithEnv(t, "bash", env, "openai", "--format-error", "json", "--header", literal, "inventory", "export", "--project-id", "proj_scope", "--family", "files")
			if size == 32768 {
				if result.code != 0 || calls.Load() != 1 || !json.Valid([]byte(result.stdout)) {
					t.Fatalf("boundary read failed: exit=%d calls=%d", result.code, calls.Load())
				}
			} else if result.code == 0 || calls.Load() != 0 || result.stdout != "" || !json.Valid([]byte(result.stderr)) {
				t.Fatalf("expected JSON rejection before request: exit=%d calls=%d", result.code, calls.Load())
			}
			if strings.Contains(result.stdout+result.stderr, strings.Repeat("q", 100)) {
				t.Fatal("custom header value reached output")
			}
			assertInventoryScopeNoCredentials(t, result)
		})
	}
}
