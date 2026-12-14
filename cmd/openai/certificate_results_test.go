package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func runCertificateMutation(t *testing.T, path, wantBody string, status int, response, input string, args ...string) mainDispatchResult {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/organization/"+path || r.Header.Get("Authorization") != "Bearer fake-admin" {
			t.Error("unexpected certificate request or credential")
		}
		body, err := io.ReadAll(r.Body)
		if err != nil || !json.Valid(body) || string(body) != wantBody {
			t.Errorf("unexpected synthetic body %q, error %v", body, err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if response != "" {
			_, err := io.WriteString(w, response)
			if err != nil {
				t.Error(err)
			}
		}
	}))
	defer server.Close()
	var stdin *os.File
	if input != "" {
		path := filepath.Join(t.TempDir(), "input")
		require.NoError(t, os.WriteFile(path, []byte(input), 0600))
		var err error
		stdin, err = os.Open(path)
		require.NoError(t, err)
		defer stdin.Close()
	}
	env := []string{"OPENAI_BASE_URL=" + server.URL + "/v1", "OPENAI_ADMIN_KEY=fake-admin", "OPENAI_API_KEY=fake-project"}
	got := runMainDispatchWithStdin(t, "bash", env, stdin, append([]string{"openai"}, args...)...)
	require.EqualValues(t, 1, calls.Load(), "%+v", got)
	return got
}

func TestMainCertificateUploadResult(t *testing.T) {
	const uploaded = `{"object":"organization.certificate","id":"cert_demo","name":"Demo","active":false,"certificate_details":{"expires_at":1900000000}}`

	path := filepath.Join(t.TempDir(), "test certificate.pem")
	require.NoError(t, os.WriteFile(path, []byte("synthetic\nPEM"), 0600))
	for _, tc := range []struct {
		name, response, want string
		status               int
		flags                []string
	}{
		{"inactive", uploaded, "Active for the organization: no", 200, nil},
		{"active", strings.Replace(uploaded, "false", "true", 1), "Active for the organization: yes", 200, []string{"--format", "text"}},
		{"omitted", `{"object":"certificate","id":"cert_demo","name":"Demo"}`, "Active for the organization: not reported", 200, nil},
		{"unknown field", `{"object":"certificate","id":"cert_demo","active":false,"other":123}`, "Other: 123", 200, nil},
		{"duplicate", `{"object":"certificate","id":"cert_demo","active":false,"active":true}`, "ID: cert_demo", 200, nil},
		{"malformed details", `{"object":"certificate","id":"cert_demo","certificate_details":"invalid"}`, "ID: cert_demo", 200, nil},
		{"malformed name", `{"object":"certificate","id":"cert_demo","name":{"error":"invalid"}}`, "ID: cert_demo", 200, nil},
		{"no content", "", "did not confirm the upload", 204, nil},
		{"accepted", uploaded, "ID: cert_demo", 202, nil},
		{"quiet", uploaded, "Active: false", 200, []string{"--quiet"}},
		{"json", uploaded, "", 200, []string{"--format", "json"}},
		{"extract", uploaded, "cert_demo", 200, []string{"--transform", "id", "--raw-output"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"admin", "certificates", "create", "--certificate", "@" + path}
			got := runCertificateMutation(t, "certificates", `{"certificate":"synthetic\nPEM"}`, tc.status, tc.response, "", append(args, tc.flags...)...)
			require.Equal(t, 0, got.code, "%+v", got)
			require.Empty(t, got.stderr)
			require.Equal(t, tc.name == "inactive", strings.Contains(got.stdout, "activate it for the intended project"))
			if tc.want == "" {
				require.JSONEq(t, uploaded, got.stdout)
				return
			}
			require.Contains(t, got.stdout, tc.want)
			if strings.HasPrefix(tc.want, "Active for") {
				require.Contains(t, got.stdout, "Certificate uploaded: cert_demo")
				require.Contains(t, got.stdout, "Name: Demo")
				if strings.Contains(tc.response, "expires_at") {
					require.Contains(t, got.stdout, "Expires at:")
					require.NotContains(t, got.stdout, "1900000000")
				}
			} else {
				require.NotContains(t, got.stdout, "Certificate uploaded")
			}
		})
	}
}

func TestMainCertificateActivationResult(t *testing.T) {
	const path = "projects/proj_demo/certificates/activate"
	const request = `{"certificate_ids":["cert_a","cert_b"]}`
	const row = `{"object":"organization.project.certificate","id":"cert_a","active":true}`
	const empty = `{"object":"organization.project.certificate.activation","data":[]}`
	const records = `{"object":"organization.project.certificate.activation","data":[` + row + `,{"id":"cert_b","active":false}]}`
	const target = "project proj_demo (cert_a, cert_b)"
	const caveat = "This command did not test mTLS enforcement."
	for _, tc := range []struct {
		name, response, want string
		status, code         int
		flags                []string
	}{
		{"empty", empty, "could not confirm activation", 200, 0, nil},
		{"partial", records, "Active: false", 200, 0, []string{"--max-items", "-1"}},
		{"missing data", `{}`, "could not confirm activation", 200, 0, nil},
		{"accepted", empty, "could not confirm activation", 202, 0, nil},
		{"no content", "", "empty response", 204, 1, nil},
		{"forbidden", `{}`, "HTTP 403", 403, 1, nil},
		{"zero", records, "", 200, 0, []string{"--max-items", "0"}},
		{"json", records, "[" + row + "]", 200, 0, []string{"--format", "json", "--max-items", "1"}},
		{"raw", records, records, 200, 0, []string{"--format", "raw"}},
		{"extract", records, "cert_a\ncert_b", 200, 0, []string{"--transform", "id", "--raw-output"}},
		{"quiet", empty, "No results.", 200, 0, []string{"--quiet"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := []string{"admin", "projects", "certificates", "activate", "proj_demo", "--project", "proj_root", "--certificate-id", "cert_a", "--certificate-id", "cert_b"}
			got := runCertificateMutation(t, path, request, tc.status, tc.response, "", append(args, tc.flags...)...)
			require.Equal(t, tc.code, got.code, "%+v", got)
			if tc.code != 0 {
				require.Empty(t, got.stdout)
			} else {
				require.Empty(t, got.stderr)
			}
			out := got.stdout + got.stderr
			switch tc.name {
			case "json", "raw":
				require.JSONEq(t, tc.want, out)
			case "extract", "quiet", "zero":
				require.Equal(t, tc.want, strings.TrimSpace(out))
			case "forbidden":
				require.Contains(t, out, tc.want)
				require.NotContains(t, out, caveat)
			default:
				require.Contains(t, out, tc.want)
				require.Contains(t, out, target)
				require.Equal(t, 1, strings.Count(out, caveat))
				require.NotContains(t, out, "Activated")
			}
		})
	}
}

func TestMainCertificateActivationInput(t *testing.T) {
	for _, tc := range []struct{ id, target string }{
		{"cert_stdin", "the organization (cert_stdin)"},
		{"private-input", "the organization"},
	} {
		body := `{"certificate_ids":["` + tc.id + `"]}`
		got := runCertificateMutation(t, "certificates/activate", body, 200, `{"data":[]}`, body, "admin:organization:certificates", "activate")
		require.Equal(t, 0, got.code, "%+v", got)
		require.Contains(t, got.stdout, "Activation request for "+tc.target+".")
		require.NotContains(t, got.stdout+got.stderr, "private-input")
	}
}

func TestMainCertificateActivationBoundsOptionalIDs(t *testing.T) {
	const response = `{"data":[]}`
	longProject := "proj_" + strings.Repeat("z", 1024)
	for _, tc := range []struct {
		name, project, ids, target string
	}{
		{"large ID", "proj_demo", `"cert_` + strings.Repeat("q", 1<<20) + `"`, "project proj_demo"},
		{"many IDs", "proj_demo", strings.Repeat(`"cert_a",`, 1000) + `"cert_b"`, "project proj_demo"},
		{"large project", longProject, `"cert_a"`, "the selected project (cert_a)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"certificate_ids":[` + tc.ids + `]}`
			path := "projects/" + tc.project + "/certificates/activate"
			args := []string{"admin", "projects", "certificates", "activate", "--project-id", tc.project}
			got := runCertificateMutation(t, path, body, 200, response, body, args...)
			require.Equal(t, 0, got.code)
			require.Empty(t, got.stderr)
			require.Less(t, len(got.stdout), 512)
			require.Contains(t, got.stdout, "Activation request for "+tc.target+".")

			got = runCertificateMutation(t, path, body, 204, "", body, args...)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Less(t, len(got.stderr), 512)
			require.Contains(t, got.stderr, "Activation request for "+tc.target+".")
		})
	}
}

func TestMainCertificateRedirectIsNotUploadConfirmation(t *testing.T) {
	for _, status := range []int{http.StatusSeeOther, http.StatusTemporaryRedirect} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/organization/certificates" {
					http.Redirect(w, r, "/other", status)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, err := io.WriteString(w, `{"object":"certificate","id":"cert_other","active":false}`)
				if err != nil {
					t.Error(err)
				}
			}))
			defer server.Close()
			got := runMainDispatchWithEnv(t, "bash", []string{"OPENAI_BASE_URL=" + server.URL, "OPENAI_ADMIN_KEY=fake-admin"},
				"openai", "admin", "certificates", "create", "--certificate", "synthetic")
			require.Equal(t, 0, got.code, "%+v", got)
			require.Contains(t, got.stdout, "ID: cert_other")
			require.NotContains(t, got.stdout, "Certificate uploaded")
			require.Empty(t, got.stderr)
		})
	}
}
