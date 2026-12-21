package browsercompanion

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestMediaConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type upload struct {
		header string
		data   []byte
	}
	uploads := make(chan upload, 2)
	receive := func(header string, body io.Reader) (func(), error) {
		data, err := io.ReadAll(body)
		if err == nil {
			uploads <- upload{header, data}
		}
		return nil, err
	}
	server := httptest.NewUnstartedServer(nil)
	origin := "http://" + server.Listener.Addr().String()
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ServeMedia(ctx, w, r, origin, "client", "server", receive)
	})
	server.Start()
	defer server.Close()
	dial := func(origin string) (*websocket.Conn, error) {
		conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/media", &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
		return conn, err
	}
	for _, other := range []string{"", "http://other.localhost"} {
		_, err := dial(other)
		require.Error(t, err)
	}
	wrong, err := dial(origin)
	require.NoError(t, err)
	defer wrong.CloseNow()
	require.NoError(t, wrong.Write(ctx, websocket.MessageText, []byte("wrong")))
	_, _, err = wrong.Read(ctx)
	require.Error(t, err, "an unauthorized client must not receive the server credential")
	require.Empty(t, uploads)
	conn, err := dial(origin)
	require.NoError(t, err)
	defer conn.CloseNow()
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte("client")))
	read := func(expected string) {
		t.Helper()
		typ, data, err := conn.Read(ctx)
		require.NoError(t, err)
		require.Equal(t, websocket.MessageText, typ)
		require.Equal(t, expected, string(data))
	}
	read("server")
	for _, want := range []upload{{"first", bytes.Repeat([]byte("fixture"), 64*1024)}, {"second", []byte("audio")}} {
		require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(want.header)))
		require.NoError(t, conn.Write(ctx, websocket.MessageBinary, want.data))
		read("ok")
		select {
		case got := <-uploads:
			require.Equal(t, want, got)
		case <-ctx.Done():
			t.Fatal("missing upload")
		}
	}
	cancel()
	wait, stop := context.WithTimeout(t.Context(), 2*time.Second)
	defer stop()
	_, _, err = conn.Read(wait)
	require.Error(t, err)
	require.NoError(t, wait.Err(), "CLI shutdown must release idle connections")
}

func TestMediaBrowser(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node.js is required for browser channel tests")
	}
	output, err := exec.CommandContext(t.Context(), node, "--test", "media_test.js").CombinedOutput()
	require.NoError(t, err, "%s", output)
}
