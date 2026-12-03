package main

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMainImageHistoryCurlBaseURL(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("curl recipes require a POSIX shell")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is unavailable")
	}

	type request struct{ uri, path, method string }
	requests := make(chan request, 16)
	png := imageGenerationPNG(t)
	response := imageGenerationResponse(png)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- request{r.RequestURI, r.URL.Path, r.Method}
		if strings.HasPrefix(r.URL.Path, "/reject/") {
			http.Error(w, "fixture rejection", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, response)
	})
	server := httptest.NewServer(handler)
	defer server.Close()
	localTLS := httptest.NewTLSServer(handler)
	defer localTLS.Close()

	home := t.TempDir()
	source := filepath.Join(home, "source.png")
	require.NoError(t, os.WriteFile(source, png, 0600))
	// Send requests for the default HTTPS host to the local TLS fixture.
	config := "insecure\nconnect-to = \"api.openai.com:443:" + localTLS.Listener.Addr().String() + "\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(home, ".curlrc"), []byte(config), 0600))
	replay := func(script string, baseEnv ...string) ([]byte, error) {
		cmd := exec.CommandContext(t.Context(), shell, "-eu", "-c", script)
		cmd.Env = append([]string{
			"PATH=" + os.Getenv("PATH"), "HOME=" + home, "CURL_HOME=" + home,
			"OPENAI_API_KEY=synthetic", "no_proxy=api.openai.com,127.0.0.1",
			"http_proxy=http://127.0.0.1:1", "https_proxy=http://127.0.0.1:1",
		}, baseEnv...)
		return cmd.Output()
	}

	for _, op := range []struct {
		name, route string
		args        []string
	}{
		{"generate", "generations", []string{"images", "generate", "--prompt", "A copper pot"}},
		{"edit", "edits", imageUploadArgs("edit", source)},
		{"variation", "variations", imageUploadArgs("create-variation", source)},
	} {
		t.Run(op.name, func(t *testing.T) {
			env := imageGenerationEnv(server, home)
			run := func(base string, args ...string) mainDispatchResult {
				scoped := append(append([]string(nil), env...), "OPENAI_BASE_URL="+base)
				return runMainDispatchWithEnv(t, "bash", scoped, append([]string{"openai"}, args...)...)
			}
			route := "/images/" + op.route
			cli := run(server.URL, op.args...)
			require.Zero(t, cli.code, cli.stderr)
			require.Equal(t, route, (<-requests).uri)
			exported := run(server.URL, "images", "history", "recipe", "latest", "--language", "curl")
			require.Zero(t, exported.code, exported.stderr)
			for _, base := range []struct{ name, input, prefix string }{
				{"root", "", ""},
				{"root slash", "/", ""},
				{"custom", "/proxy/v1", "/proxy/v1"},
				{"custom slash", "/proxy/v1/", "/proxy/v1"},
				{"extra separators", "/proxy//v1///", "/proxy//v1//"},
				{"query and fragment", "/proxy/v1/?version=one#section", "/proxy/v1"},
				{"escaped delimiters", "/proxy/a%3Fb%23c/", "/proxy/a%3Fb%23c"},
				{"literal braces", "/proxy/{a,b}/", "/proxy/{a,b}"},
			} {
				t.Run(base.name, func(t *testing.T) {
					direct := run(server.URL+base.input, op.args...)
					require.Zero(t, direct.code, direct.stderr)
					observed := <-requests
					out, err := replay(exported.stdout, "OPENAI_BASE_URL="+server.URL+base.input)
					require.NoError(t, err)
					require.Equal(t, response, string(out))
					actual := <-requests
					require.Equal(t, http.MethodPost, actual.method)
					require.Equal(t, base.prefix+route, actual.uri)
					require.Equal(t, observed.path, actual.path)
					require.Empty(t, requests, "curl must send exactly one request")
				})
			}
			for _, env := range [][]string{nil, {"OPENAI_BASE_URL="}} {
				out, err := replay(exported.stdout, env...)
				require.NoError(t, err)
				require.Equal(t, response, string(out))
				require.Equal(t, "/v1"+route, (<-requests).uri)
			}
			out, err := replay(exported.stdout, "OPENAI_BASE_URL="+server.URL+"/reject/")
			var exit *exec.ExitError
			require.True(t, errors.As(err, &exit))
			require.Equal(t, 22, exit.ExitCode())
			require.Equal(t, "fixture rejection\n", string(out))
			require.Equal(t, "/reject"+route, (<-requests).uri)
		})
	}
}
