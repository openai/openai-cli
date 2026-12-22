package browsercompanion

import (
	"context"
	"crypto/subtle"
	_ "embed"
	"io"
	"net/http"
	"time"

	"github.com/coder/websocket"
)

//go:embed media.js
var mediaScript []byte

func ServeMediaScript(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Write(mediaScript)
}

// ServeMedia authenticates both ends of one connection with independent
// credentials from the private launch file. Only the CLI sends the proof.
// Each upload is one text metadata message followed by one binary message.
// A final callback delivers an accepted result even if the receipt is lost.
func ServeMedia(ctx context.Context, w http.ResponseWriter, r *http.Request, origin, token, proof string, receive func(string, io.Reader) (finish func(), err error)) {
	if token == "" || proof == "" || r.Header.Get("Origin") != origin || !SameOrigin(r, origin) {
		http.Error(w, "Reopen this page from the CLI.", http.StatusForbidden)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	// Server.Close does not own upgraded connections. Use the CLI lifetime
	// for both idle reads and a shutdown during a transfer.
	auth, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	typ, credential, err := conn.Read(auth)
	if err != nil || typ != websocket.MessageText || subtle.ConstantTimeCompare(credential, []byte(token)) != 1 {
		return
	}
	if err := conn.Write(auth, websocket.MessageText, []byte(proof)); err != nil {
		return
	}
	cancel()
	for {
		typ, header, err := conn.Read(ctx)
		if err != nil || typ != websocket.MessageText {
			return
		}
		// Stream the browser's binary message with the same size policy as the
		// existing upload handlers. Keep the default limit on control messages.
		conn.SetReadLimit(-1)
		typ, body, err := conn.Reader(ctx)
		if err != nil || typ != websocket.MessageBinary {
			return
		}
		finish, receiveErr := receive(string(header), body)
		if finish != nil {
			// A complete multipart body may precede the final WebSocket frame.
			// Once accepted, deliver the result on every exit from this transfer.
			defer finish()
		}
		if _, err := io.Copy(io.Discard, body); err != nil {
			return
		}
		conn.SetReadLimit(32768)
		receipt := "ok"
		if receiveErr != nil {
			receipt = "error"
		}
		err = conn.Write(ctx, websocket.MessageText, []byte(receipt))
		if finish != nil || err != nil {
			return
		}
	}
}
