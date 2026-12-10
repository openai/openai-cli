package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	mtlstest "github.com/openai/openai-cli/internal/testutil/mtls"
	"github.com/stretchr/testify/require"
)

const doctorTransportKey = "synthetic-doctor-transport-key"

func doctorTransportEnv(t *testing.T, endpoint string) []string {
	t.Helper()
	return append(authStatusEnvironment(t), "GOPROXY=off", "OPENAI_BASE_URL="+endpoint,
		"OPENAI_API_KEY="+doctorTransportKey, "OPENAI_ADMIN_KEY=synthetic-doctor-admin")
}

func assertDoctorTransport(t *testing.T, got mainDispatchResult, reason string, status int, private ...string) {
	t.Helper()
	assertAuthStatusPrivate(t, got, append(private, doctorTransportKey, "synthetic-doctor-admin", "synthetic-private")...)
	want := "error"
	if reason == "" {
		want = "ok"
		require.Zero(t, got.code, got.stderr)
		require.Empty(t, got.stderr)
	} else {
		require.Equal(t, 1, got.code)
		require.True(t, json.Valid([]byte(got.stderr)), got.stderr)
	}
	report := decodeDoctor(t, got)
	require.False(t, report.Offline)
	for _, check := range report.Checks {
		if check.Name == "online" {
			require.Equal(t, want, check.Status)
			if reason != "" {
				require.Equal(t, reason, check.Reason)
			}
			require.Equal(t, status, check.HTTPStatus)
			require.NotEmpty(t, check.Detail)
			return
		}
	}
	t.Fatal("missing online check")
}

func TestMainDoctorOnlineRedirects(t *testing.T) {
	target, visits := localUtilitiesRequestTrap(t)
	for _, tc := range []struct {
		name, location string
		code           int
	}{
		{"same origin", "/synthetic-private", 307},
		{"cross origin", target.URL + "/?token=synthetic-private", 307},
		{"malformed", target.URL + "/synthetic-private%xy", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+doctorTransportKey {
					t.Error("expected one authorized model list request")
				}
				w.Header().Set("Location", tc.location)
				w.Header().Set("X-Request-Id", "synthetic-private")
				w.WriteHeader(http.StatusTemporaryRedirect)
			}))
			defer server.Close()
			env := doctorTransportEnv(t, server.URL+"/v1")
			got := runMainDispatchWithEnv(t, "bash", env, "openai", "doctor", "--online", "--debug", "--format=json")
			require.EqualValues(t, 1, requests.Load())
			require.Zero(t, visits.Load())
			assertDoctorTransport(t, got, "redirect", tc.code, server.URL, target.URL)
		})
	}
}

func TestMainDoctorOnlineProxy(t *testing.T) {
	var connects, connections atomic.Int32
	proxy := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connects.Add(1)
		if r.Method != http.MethodConnect || r.Host != "synthetic-private.invalid:443" || r.Header.Get("Authorization") != "" {
			t.Error("expected a CONNECT without API authorization")
		}
		// Refuse the tunnel. Never resolve or contact the requested host.
		w.Header().Set("Proxy-Authenticate", "synthetic-private")
		w.WriteHeader(http.StatusProxyAuthRequired)
	}))
	proxy.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	proxy.Start()
	defer proxy.Close()
	env := doctorTransportEnv(t, "https://synthetic-private.invalid/v1")
	got := runMainDispatchWithEnv(t, "bash", adminCredentialsProxyEnv(proxy.URL, env),
		"openai", "doctor", "--online", "--format=json")
	require.EqualValues(t, 1, connects.Load())
	assertDoctorTransport(t, got, "proxy", http.StatusProxyAuthRequired, proxy.URL)

	cert, key := adminCredentialsMTLSFiles(t)
	env = adminCredentialsProxyEnv(strings.Replace(proxy.URL, "http:", "https:", 1), env)
	got = runMainDispatchWithEnv(t, "bash", env, "openai", "doctor", "--online", "--format=json",
		"--mtls-client-cert-file", cert, "--mtls-client-key-file", key)
	require.EqualValues(t, 1, connections.Load(), "mTLS must reject an HTTPS proxy before dialing it")
	assertDoctorTransport(t, got, "proxy", 0, cert, key, proxy.URL)
}

func TestMainDoctorOnlineTLS(t *testing.T) {
	// Trust only this test's server in the child, including on systems that ignore SSL_CERT_FILE.
	if encoded := os.Getenv("OPENAI_CLI_TEST_DOCTOR_ROOT"); encoded != "" {
		base, err := url.Parse(os.Getenv("OPENAI_BASE_URL"))
		require.NoError(t, err)
		require.True(t, base.Scheme == "https" && net.ParseIP(base.Hostname()).IsLoopback())
		require.True(t, os.Getenv("OPENAI_API_KEY") == doctorTransportKey)
		der, err := base64.StdEncoding.DecodeString(encoded)
		require.NoError(t, err)
		root, err := x509.ParseCertificate(der)
		require.NoError(t, err)
		roots := x509.NewCertPool()
		roots.AddCert(root)
		http.DefaultTransport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
		os.Args = []string{"openai", "doctor", "--online", "--format=json"}
		main()
		os.Exit(0)
	}

	pki := mtlstest.NewPKI(t)
	roots := x509.NewCertPool()
	require.True(t, roots.AppendCertsFromPEM(pki.RootPEM))
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer "+doctorTransportKey {
			t.Error("expected a GET with the API credential over mutual TLS")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
	}))
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: roots, MinVersion: tls.VersionTLS12}
	server.StartTLS()
	defer server.Close()
	cert, key := mtlstest.WriteClientFiles(t, pki.ClientChainPEM, pki.ClientKeyPEM)
	env := append(doctorTransportEnv(t, server.URL+"/v1"), "OPENAI_MTLS_CLIENT_CERT_FILE="+cert, "OPENAI_MTLS_CLIENT_KEY_FILE="+key)
	got := runMainDispatchWithEnv(t, "bash", env, "openai", "doctor", "--online", "--format=json")
	require.Zero(t, requests.Load())
	assertDoctorTransport(t, got, "tls", 0, cert, key, server.URL)

	binary, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, binary, "-test.run=^TestMainDoctorOnlineTLS$")
	child.Env = append(env, "OPENAI_CLI_TEST_DOCTOR_ROOT="+base64.StdEncoding.EncodeToString(server.Certificate().Raw))
	if systemRoot, ok := os.LookupEnv("SystemRoot"); ok {
		child.Env = append(child.Env, "SystemRoot="+systemRoot)
	}
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	require.NoError(t, child.Run(), stderr.String())
	require.EqualValues(t, 1, requests.Load())
	assertDoctorTransport(t, mainDispatchResult{0, stdout.String(), stderr.String()}, "", http.StatusOK, cert, key, server.URL)
}
