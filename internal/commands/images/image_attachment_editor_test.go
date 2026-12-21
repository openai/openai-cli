package images

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
)

func TestImageAttachmentEditorPreservesInputsAndRollsBackFailures(t *testing.T) {
	const origin = "http://studio.localhost:1555"
	var raster bytes.Buffer
	require.NoError(t, png.Encode(&raster, image.NewNRGBA(image.Rect(0, 0, 5, 3))))
	old := filepath.Join(t.TempDir(), "original.png")
	require.NoError(t, os.WriteFile(old, raster.Bytes(), 0600))
	editor := &attachmentEditor{
		origin: origin, token: "test-only", folder: t.TempDir(), finish: make(chan *editAttachments, 1),
		initial: editAttachments{sources: []string{old}},
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	require.NoError(t, writer.WriteField("keep", "0"))
	for _, name := range []string{"source", "markup"} {
		part, err := writer.CreateFormFile(name, "../../input.png")
		require.NoError(t, err)
		_, err = part.Write(raster.Bytes())
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	call := func(path, originHeader, token string, data []byte) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, origin+path, bytes.NewReader(data))
		req.Header.Set("Origin", originHeader)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", writer.FormDataContentType())
		res := httptest.NewRecorder()
		editor.ServeHTTP(res, req)
		return res
	}
	require.Equal(t, http.StatusForbidden, call("/save", origin, "another session", body.Bytes()).Code)
	require.Equal(t, http.StatusForbidden, call("/save", "http://other.localhost", editor.token, body.Bytes()).Code)
	require.Equal(t, http.StatusBadRequest, call("/save", origin, editor.token, body.Bytes()[:body.Len()-12]).Code)
	entries, err := os.ReadDir(editor.folder)
	require.NoError(t, err)
	require.Empty(t, entries, "failed writes must remove the entire staging directory")
	require.Equal(t, http.StatusNoContent, call("/save", origin, editor.token, body.Bytes()).Code)
	saved := <-editor.finish
	require.Equal(t, []string{old}, saved.sources[:1])
	require.Len(t, saved.sources, 2)
	require.NotEqual(t, saved.sources[1], saved.markup)
	for _, path := range []string{old, saved.sources[1], saved.markup} {
		got, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, raster.Bytes(), got)
		info, err := os.Stat(path)
		require.NoError(t, err)
		if runtime.GOOS != "windows" {
			require.Zero(t, info.Mode().Perm()&0077)
		}
	}
	require.Equal(t, http.StatusConflict, call("/cancel", origin, editor.token, nil).Code)
}

func TestImageAttachmentPreviewAndCancelAreSessionBound(t *testing.T) {
	const origin = "http://studio.localhost:1555"
	editor := &attachmentEditor{origin: origin, token: "test-only", folder: t.TempDir(), finish: make(chan *editAttachments, 1)}
	for _, test := range []struct {
		method, host, path, token string
		code                      int
	}{
		{"GET", "localhost:1555", "/", "", http.StatusForbidden},
		{"GET", "studio.localhost:1555", "/inputs", "", http.StatusForbidden},
		{"GET", "studio.localhost:1555", "/input/99", "test-only", http.StatusNotFound},
		{"GET", "studio.localhost:1555", "/inputs", "test-only", http.StatusOK},
		{"POST", "studio.localhost:1555", "/cancel", "test-only", http.StatusNoContent},
	} {
		req := httptest.NewRequest(test.method, origin+test.path, nil)
		req.Host = test.host
		req.Header.Set("Origin", origin)
		req.Header.Set("Authorization", "Bearer "+test.token)
		out := httptest.NewRecorder()
		editor.ServeHTTP(out, req)
		require.Equal(t, test.code, out.Code)
	}
	require.Nil(t, <-editor.finish)
}

func TestAttachmentMediaCommitsAfterReceipt(t *testing.T) {
	editor := &attachmentEditor{folder: t.TempDir(), finish: make(chan *editAttachments, 1)}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("source", "sample.png")
	require.NoError(t, err)
	require.NoError(t, png.Encode(part, image.NewNRGBA(image.Rect(0, 0, 4, 3))))
	require.NoError(t, form.Close())

	_, err = editor.receiveMedia("invalid", &body)
	require.Error(t, err)
	require.False(t, editor.closed)
	finish, err := editor.receiveMedia(form.FormDataContentType(), &body)
	require.NoError(t, err)
	require.True(t, editor.closed)
	require.Empty(t, editor.finish)
	finish()
	require.Len(t, editor.finish, 1)
	saved := <-editor.finish
	require.Len(t, saved.sources, 1)
	require.FileExists(t, saved.sources[0])
}

func TestAttachmentMediaDisconnectAfterMultipartBoundary(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server := httptest.NewUnstartedServer(nil)
	editor := &attachmentEditor{
		ctx: ctx, origin: "http://" + server.Listener.Addr().String(),
		token: "client", proof: "server", folder: t.TempDir(), finish: make(chan *editAttachments, 1),
	}
	done := make(chan struct{})
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		editor.ServeHTTP(w, r)
	})
	server.Start()
	defer server.Close()
	conn, _, err := websocket.Dial(ctx, server.URL+"/media", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {editor.origin}},
	})
	require.NoError(t, err)
	defer conn.CloseNow()
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(editor.token)))
	_, proof, err := conn.Read(ctx)
	require.NoError(t, err)
	require.Equal(t, editor.proof, string(proof))

	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormFile("source", "sample.png")
	require.NoError(t, err)
	require.NoError(t, png.Encode(part, image.NewNRGBA(image.Rect(0, 0, 4, 3))))
	require.NoError(t, form.Close())
	require.NoError(t, conn.Write(ctx, websocket.MessageText, []byte(form.FormDataContentType())))
	message, err := conn.Writer(ctx, websocket.MessageBinary)
	require.NoError(t, err)
	// Flush the multipart boundary but drop the connection before the final frame.
	_, err = message.Write(append(body.Bytes(), make([]byte, 64*1024)...))
	require.NoError(t, err)
	require.NoError(t, conn.CloseNow())
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("editor did not return after disconnect")
	}
	require.True(t, editor.closed)
	require.Len(t, editor.finish, 1)
	saved := <-editor.finish
	require.Len(t, saved.sources, 1)
	require.FileExists(t, saved.sources[0])
}
