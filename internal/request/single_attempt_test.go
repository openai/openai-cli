package request

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
	"golang.org/x/net/http2"
	"golang.org/x/net/http2/hpack"
)

func TestBodylessCancelHTTP2Reset(t *testing.T) {
	for _, tc := range []struct {
		name      string
		confirmed bool
		requests  int32
		lastReset http2.ErrCode
	}{
		{"confirmed", true, 1, http2.ErrCodeRefusedStream},
		{"script", false, 2, http2.ErrCodeCancel},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewUnstartedServer(nil)
			server.EnableHTTP2 = true
			server.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
				"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) {
					resetRequests(t, conn, &requests, http.MethodPost, "/v1/batches/batch_test/cancel")
				},
			}
			server.StartTLS()
			defer server.Close()

			err := cancelSyntheticBatch(t, server.Client(), server.URL, tc.confirmed)
			require.Equal(t, tc.requests, requests.Load())
			require.ErrorContains(t, err, tc.lastReset.String())
		})
	}
}

// The peer refuses the first stream before sending headers. A different reset
// on any subsequent stream makes a replay observable without a retry backoff.
func resetRequests(t *testing.T, conn *tls.Conn, requests *atomic.Int32, method, path string) {
	t.Helper()
	preface := make([]byte, len(http2.ClientPreface))
	_, err := io.ReadFull(conn, preface)
	if !assert.NoError(t, err) || !assert.Equal(t, http2.ClientPreface, string(preface)) {
		return
	}
	framer := http2.NewFramer(conn, conn)
	framer.ReadMetaHeaders = hpack.NewDecoder(4096, nil)
	if !assert.NoError(t, framer.WriteSettings()) {
		return
	}
	for {
		frame, err := framer.ReadFrame()
		if err != nil {
			return
		}
		switch frame := frame.(type) {
		case *http2.SettingsFrame:
			if !frame.IsAck() && !assert.NoError(t, framer.WriteSettingsAck()) {
				return
			}
		case *http2.MetaHeadersFrame:
			assert.Equal(t, method, frame.PseudoValue("method"))
			assert.Equal(t, path, frame.PseudoValue("path"))
			code := http2.ErrCodeRefusedStream
			if requests.Add(1) > 1 {
				code = http2.ErrCodeCancel
			}
			if !assert.NoError(t, framer.WriteRSTStream(frame.StreamID, code)) {
				return
			}
		}
	}
}

func TestConfirmedBodylessCancelHTTP1(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.True(t, r.URL.IsAbs(), "expected a proxied request")
		assert.Equal(t, "0", r.Header.Get("Content-Length"))
		assert.Empty(t, r.TransferEncoding)
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Empty(t, body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	proxy, err := url.Parse(server.URL)
	require.NoError(t, err)
	server.Client().Transport.(*http.Transport).Proxy = func(req *http.Request) (*url.URL, error) {
		assert.Equal(t, http.MethodPost, req.Method)
		assert.Equal(t, "/v1/batches/batch_test/cancel", req.URL.Path)
		return proxy, nil
	}
	require.NoError(t, cancelSyntheticBatch(t, server.Client(), server.URL, true))
}

func TestConfirmedBodylessCancelInternationalHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	defer server.Close()
	transport := server.Client().Transport.(*http.Transport)
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		assert.Equal(t, "xn--bcher-kva.example:80", address)
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}
	require.NoError(t, cancelSyntheticBatch(t, server.Client(), "http://bücher.example", true))
}

func cancelSyntheticBatch(t *testing.T, httpClient *http.Client, baseURL string, confirmed bool) error {
	t.Helper()
	key := "synthetic"
	if strings.HasPrefix(baseURL, "http://") {
		// Exercise the configured proxy and dialer. Authenticated HTTP bypasses both.
		key = ""
	}
	opts := []option.RequestOption{
		option.WithBaseURL(baseURL + "/v1"), option.WithAPIKey(key),
		option.WithHTTPClient(httpClient), option.WithMaxRetries(0),
	}
	if confirmed {
		command := &cli.Command{Metadata: map[string]any{MTLSHTTPClientMetadata: httpClient}}
		opts = append(opts, ConfirmedMutationOptions(command, false)...)
	}
	client := openai.NewClient(opts...)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := client.Batches.Cancel(ctx, "batch_test")
	return err
}

func TestLoopbackSingleAttemptAfterRedirectedRead(t *testing.T) {
	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer synthetic", r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/models":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/page":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"list","data":[]}`)
		case "/v1/batches/batch_test/cancel":
			assert.Equal(t, "synthetic", r.Header.Get("Idempotency-Key"))
			writes.Add(1)
			panic(http.ErrAbortHandler)
		default:
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
	}))
	defer server.Close()
	t.Setenv("OPENAI_BASE_URL", server.URL+"/v1")
	t.Setenv("OPENAI_API_KEY", "synthetic")
	// Caller headers must not disable the single-attempt policy.
	t.Setenv("OPENAI_CUSTOM_HEADERS", "Connection: keep-alive")
	command := &cli.Command{Name: "openai"}
	opts := append(DefaultOptions(command, "test"), SingleAttemptOptions(command)...)
	client := openai.NewClient(opts...)
	_, err := client.Models.List(t.Context())
	require.NoError(t, err)
	_, err = client.Batches.Cancel(t.Context(), "batch_test", option.WithHeader("Idempotency-Key", "synthetic"))
	require.Error(t, err)
	require.Equal(t, int32(1), writes.Load(), "a dropped response must not replay the write on a reused connection")
}

func TestDoctorDiagnosticClientDoesNotReplayHTTP2(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewUnstartedServer(nil)
	server.EnableHTTP2 = true
	server.Config.TLSNextProto = map[string]func(*http.Server, *tls.Conn, http.Handler){
		"h2": func(_ *http.Server, conn *tls.Conn, _ http.Handler) {
			resetRequests(t, conn, &requests, http.MethodGet, "/v1/models")
		},
	}
	server.StartTLS()
	defer server.Close()
	root := &cli.Command{Metadata: map[string]any{MTLSHTTPClientMetadata: server.Client()}}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/v1/models", nil)
	require.NoError(t, err)
	_, err = DiagnosticClient(root).Do(req)
	require.ErrorContains(t, err, http2.ErrCodeRefusedStream.String())
	require.EqualValues(t, 1, requests.Load())
}
