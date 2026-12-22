package images

import (
	"context"

	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/openai/openai-cli/internal/browsercompanion"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed attachments/index.html attachments/editor.js attachments/editor.css
var attachmentAssets embed.FS

type editAttachments struct {
	sources []string
	markup  string
}

type attachmentEditor struct {
	initial                      editAttachments
	origin, token, proof, folder string
	ctx                          context.Context
	finish                       chan *editAttachments
	mu                           sync.Mutex
	closed                       bool
}

func openAttachmentEditor(ctx context.Context, initial editAttachments, open func(context.Context, string) error) (editAttachments, error) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return initial, err
	}
	defer listener.Close()

	cache, err := os.UserCacheDir()
	if err != nil {
		return initial, err
	}
	// A unique localhost origin isolates this session from previous local applications.
	origin := "http://" + net.JoinHostPort(strings.ToLower(rand.Text())+".localhost", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))
	mediaCtx, stopMedia := context.WithCancel(ctx)
	defer stopMedia()
	editor := &attachmentEditor{ctx: mediaCtx, initial: initial, origin: origin, token: rand.Text(), proof: rand.Text(), folder: filepath.Join(cache, "openai", "image-attachments"), finish: make(chan *editAttachments, 1)}
	launchFile, cleanup, err := browsercompanion.LaunchFile(origin, editor.token, editor.proof)
	if err != nil {
		return initial, err
	}
	defer cleanup()
	server := &http.Server{Handler: editor, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: time.Minute}
	ended := make(chan error, 1)
	go func() { ended <- server.Serve(listener) }()
	defer func() {
		// Stop active readers on cancellation and wait for any commit in progress.
		stopMedia()
		server.Close()
		editor.mu.Lock()
		editor.closed = true
		editor.mu.Unlock()
	}()
	path := filepath.ToSlash(launchFile)
	if runtime.GOOS == "windows" {
		path = "/" + path
	}
	openCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = open(openCtx, (&url.URL{Scheme: "file", Path: path}).String())
	cancel()
	if err != nil {
		return initial, err
	}
	select {
	case result := <-editor.finish:
		if result == nil {
			return initial, context.Canceled
		}
		return *result, nil
	case <-ctx.Done():
		return initial, ctx.Err()
	case err := <-ended:
		return initial, err
	}
}

func (e *attachmentEditor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src blob:; connect-src 'self' ws://"+strings.TrimPrefix(e.origin, "http://")+"; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	if r.Host != strings.TrimPrefix(e.origin, "http://") {
		http.Error(w, "Unknown editor.", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet {
		var asset, kind string
		switch r.URL.Path {
		case "/":
			asset, kind = "index.html", "text/html; charset=utf-8"
		case "/media.js":
			browsercompanion.ServeMediaScript(w)
			return
		case "/media":
			browsercompanion.ServeMedia(e.ctx, w, r, e.origin, e.token, e.proof, e.receiveMedia)
			return
		case "/editor.js":
			asset, kind = "editor.js", "text/javascript; charset=utf-8"
		case "/editor.css":
			asset, kind = "editor.css", "text/css; charset=utf-8"
		}
		if asset != "" {
			b, _ := attachmentAssets.ReadFile("attachments/" + asset)
			w.Header().Set("Content-Type", kind)
			w.Write(b)
			return
		}
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+e.token)) != 1 || !browsercompanion.SameOrigin(r, e.origin) {
		http.Error(w, "Open the editor from this CLI session.", http.StatusForbidden)
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/inputs":
		names := make([]string, 0, len(e.initial.sources))
		for _, path := range e.initial.sources {
			names = append(names, filepath.Base(path))
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(struct {
			Sources []string `json:"sources"`
			Markup  bool     `json:"markup"`
		}{names, e.initial.markup != ""})
	case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/input/"):
		id := strings.TrimPrefix(r.URL.Path, "/input/")
		path := e.initial.markup
		if id != "markup" {
			n, err := strconv.Atoi(id)
			if err != nil || n < 0 || n >= len(e.initial.sources) {
				http.NotFound(w, r)
				return
			}
			path = e.initial.sources[n]
		}
		if path == "" {
			http.NotFound(w, r)
			return
		}
		file, kind, err := openAttachmentImage(path)
		if err != nil {
			http.Error(w, "Could not preview this source.", http.StatusUnprocessableEntity)
			return
		}
		defer file.Close()
		w.Header().Set("Content-Type", kind)
		io.Copy(w, file)
	case r.Method == http.MethodPost && (r.URL.Path == "/save" || r.URL.Path == "/cancel"):
		e.mu.Lock()
		defer e.mu.Unlock()
		if e.closed {
			http.Error(w, "Editor already closed.", http.StatusConflict)
			return
		}
		next := e.initial
		if r.URL.Path == "/save" {
			var err error
			next, err = e.save(r)
			if err != nil {
				http.Error(w, "Could not store the selected images. Check their format and local storage.", http.StatusBadRequest)
				return
			}
		}
		e.closed = true
		w.WriteHeader(http.StatusNoContent)
		http.NewResponseController(w).Flush()
		if r.URL.Path == "/cancel" {
			e.finish <- nil
		} else {
			e.finish <- &next
		}
	default:
		http.NotFound(w, r)
	}
}

func (e *attachmentEditor) receiveMedia(contentType string, body io.Reader) (func(), error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, errors.New("editor already closed")
	}
	r := &http.Request{Header: make(http.Header), Body: io.NopCloser(body)}
	r.Header.Set("Content-Type", contentType)
	next, err := e.save(r)
	if err != nil {
		return nil, err
	}
	e.closed = true
	return func() { e.finish <- &next }, nil
}

func openAttachmentImage(path string) (*os.File, string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() {
		return nil, "", errors.New("select a regular image file")
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, "", err
	}
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		file.Close()
		return nil, "", errors.New("image file changed while opening")
	}
	var signature [512]byte
	n, err := file.ReadAt(signature[:], 0)
	if err != nil && !errors.Is(err, io.EOF) {
		file.Close()
		return nil, "", err
	}
	kind := http.DetectContentType(signature[:n])
	switch kind {
	case "image/png", "image/jpeg", "image/webp":
		return file, kind, nil
	}
	file.Close()
	return nil, "", errors.New("choose a PNG, JPEG or WebP image")
}

func (e *attachmentEditor) save(r *http.Request) (result editAttachments, err error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return result, err
	}
	var directory string
	defer func() {
		if directory != "" && (err != nil || len(result.sources) == 0 && result.markup == "") {
			os.RemoveAll(directory)
		}
	}()
	newFile := func() (string, error) {
		if directory == "" {
			if err := os.MkdirAll(e.folder, 0700); err != nil {
				return "", err
			}
			directory, err = browsercompanion.PrivateDirectory(e.folder, "edit-")
			if err != nil {
				return "", err
			}
		}
		return directory, nil
	}
	var markup bool
	for {
		part, nextErr := reader.NextPart()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return result, nextErr
		}
		switch part.FormName() {
		case "keep":
			var index int
			if err := json.NewDecoder(part).Decode(&index); err != nil || index < 0 || index >= len(e.initial.sources) {
				return result, errors.New("invalid source selection")
			}
			result.sources = append(result.sources, e.initial.sources[index])
		case "source", "markup":
			isMarkup := part.FormName() == "markup"
			if isMarkup && markup {
				return result, errors.New("provide only one markup layer")
			}
			dir, err := newFile()
			if err != nil {
				return result, err
			}
			file, err := os.CreateTemp(dir, "image-")
			if err != nil {
				return result, err
			}
			_, copyErr := io.Copy(file, part)
			err = errors.Join(copyErr, file.Close())
			if err != nil {
				return result, err
			}
			verified, kind, err := openAttachmentImage(file.Name())
			if err != nil {
				return result, err
			}
			verified.Close()
			if isMarkup && kind != "image/png" {
				return result, errors.New("markup must be a transparent PNG")
			}
			path := file.Name() + "." + strings.TrimPrefix(kind, "image/")
			if err = os.Rename(file.Name(), path); err != nil {
				return result, err
			}
			if isMarkup {
				result.markup = path
				markup = true
			} else {
				result.sources = append(result.sources, path)
			}
		case "keepMarkup":
			if markup || e.initial.markup == "" {
				return result, errors.New("no markup to reuse")
			}
			result.markup = e.initial.markup
			markup = true
		default:
			return result, errors.New("unknown attachment part")
		}
		if len(result.sources) > 16 {
			return result, errors.New("edits accept up to sixteen source images")
		}
	}
	if result.markup != "" {
		if len(result.sources) == 0 {
			return result, errors.New("markup requires a source")
		}
		if result.markup == e.initial.markup && (len(e.initial.sources) == 0 || result.sources[0] != e.initial.sources[0]) {
			return result, errors.New("markup belongs to another source")
		}
	}
	return result, nil
}

func attachmentStatus(count int) string {
	if count == 0 {
		return "Attach or mark images"
	}
	return fmt.Sprintf("Review %d edit input(s)", count)
}
