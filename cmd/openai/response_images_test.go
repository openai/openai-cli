package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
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

const responseImageFixture = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/xWkAAAAASUVORK5CYII="

func responseImageItem(id, encoded string) string {
	return fmt.Sprintf(`{"type":"image_generation_call","id":%q,"status":"completed","result":%q}`, id, encoded)
}

func TestMainResponseImages(t *testing.T) {
	// Cross common event and pipe buffer sizes with an in-memory fixture.
	png, err := base64.StdEncoding.DecodeString(responseImageFixture)
	require.NoError(t, err)
	large := append(bytes.Clone(png), make([]byte, 2<<20)...)
	item := responseImageItem("../provider-controlled", base64.StdEncoding.EncodeToString(large))
	body := strings.Replace(answerOnlyResponse, `"output":[`, `"output":[`+item+",", 1)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		request, _ := io.ReadAll(r.Body)
		if strings.Contains(string(request), "image_output_dir") || strings.Contains(r.URL.RawQuery, "image_output_dir") {
			t.Error("local option reached API")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()

	for _, method := range []string{"create", "retrieve"} {
		t.Run(method, func(t *testing.T) {
			dir := t.TempDir()
			args := []string{"responses", method}
			if method == "create" {
				args = append(args, "--input", "fixture", "--model", "fake-model")
			} else {
				args = append(args, "resp_fixture")
			}
			require.Contains(t, runReadableCommand(t, server, append(args, "--help")...).stdout, "--image-output-dir")
			sentinel := filepath.Join(dir, "response-image-1.png")
			require.NoError(t, os.WriteFile(sentinel, []byte("keep"), 0600))
			jsonArgs := append([]string{"--format", "json"}, args...)
			baseline := runReadableCommand(t, server, jsonArgs...)
			require.Equal(t, 0, baseline.code, baseline.stderr)
			saved := runReadableCommand(t, server, append(jsonArgs, "--image-output-dir", dir)...)
			require.Equal(t, 0, saved.code, saved.stderr)
			require.Empty(t, saved.stderr)
			require.True(t, baseline.stdout == saved.stdout, "saving changed raw response output")
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 2)
			data, err := os.ReadFile(sentinel)
			require.NoError(t, err)
			require.Equal(t, "keep", string(data))
			data, err = os.ReadFile(filepath.Join(dir, "response-image-1-2.png"))
			require.NoError(t, err)
			require.True(t, bytes.Equal(large, data), "saved bytes differ")
			before := requests.Load()
			for _, bad := range []string{"", filepath.Join(dir, "missing")} {
				result := runReadableCommand(t, server, append(args, "--image-output-dir", bad)...)
				require.NotZero(t, result.code)
				require.Contains(t, result.stderr, "--image-output-dir")
			}
			require.Equal(t, before, requests.Load(), "invalid directory reached the API")
		})
	}
}

func TestMainResponseImagesStreaming(t *testing.T) {
	item := responseImageItem("ig_first", responseImageFixture)
	other := responseImageItem("ig_other", responseImageFixture)
	body := strings.Replace(answerOnlyResponse, `"output":[`, `"output":[`+item+","+other+",", 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		writeStreamingTextEvent(w, `{"type":"response.image_generation_call.partial_image","item_id":"ig_first","output_index":0,"partial_image_index":0,"partial_image_b64":"ignored-in-pipe"}`)
		event := `{"type":"response.output_item.done","output_index":0,"item":` + item + "}"
		writeStreamingTextEvent(w, event)
		writeStreamingTextEvent(w, event)
		writeStreamingTextEvent(w, `{"type":"response.completed","response":`+body+"}")
	}))
	defer server.Close()
	for _, method := range []string{"create", "retrieve"} {
		t.Run(method, func(t *testing.T) {
			dir := t.TempDir()
			args := streamingTextArgs("responses")
			if method == "create" {
				args = append(args, "--answer-only")
			} else {
				args = []string{"responses", "retrieve", "resp_fixture", "--stream=true"}
			}
			base := runReadableCommand(t, server, args...)
			require.Equal(t, 0, base.code, base.stderr)
			saved := runReadableCommand(t, server, append(args, "--image-output-dir", dir)...)
			require.Equal(t, base, saved)
			if method == "create" {
				require.Equal(t, "Hello!\n\nNext paragraph.\n", saved.stdout)
			}
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			require.Len(t, entries, 2, "duplicate result saved or final-only image omitted")
		})
	}
}

func TestMainResponseImagesInterruptedStream(t *testing.T) {
	const delta = `{"type":"response.output_text.delta","output_index":1,"content_index":0,"delta":"saved"}`
	disconnected := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(disconnected)
		w.Header().Set("Content-Type", "text/event-stream")
		writeStreamingTextEvent(w, `{"type":"response.output_item.done","output_index":0,"item":`+responseImageItem("ig_done", responseImageFixture)+"}")
		writeStreamingTextEvent(w, `{"type":"response.image_generation_call.partial_image","item_id":"ig_pending","output_index":2,"partial_image_index":0,"partial_image_b64":"incomplete"}`)
		writeStreamingTextEvent(w, delta)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	dir := t.TempDir()
	child, out, stderr, ctx := startStreamingTextCommand(t, server, append(streamingTextArgs("responses"), "--answer-only", "--image-output-dir", dir)...)
	readStreamingTextPrefix(t, ctx, out, "saved")
	require.NoError(t, child.Process.Signal(os.Interrupt))
	require.Error(t, child.Wait())
	require.NotContains(t, stderr.String(), "incomplete")
	select {
	case <-disconnected:
	case <-ctx.Done():
		t.Fatal("server did not see cancellation")
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, entries, 1)
	require.Equal(t, "response-image-1.png", entries[0].Name())
}

func TestMainResponseImagesMalformedFinal(t *testing.T) {
	good := responseImageItem("ig_good", responseImageFixture)
	body := `{"object":"response","status":"completed","output":[` + responseImageItem("ig_bad", "private-invalid-data") + "," + good + `]}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	defer server.Close()
	dir := t.TempDir()
	result := runReadableCommand(t, server, "responses", "retrieve", "resp_fixture", "--image-output-dir", dir)
	require.NotZero(t, result.code)
	require.NotContains(t, result.stderr, "private-invalid-data")
	require.Contains(t, result.stderr, "Could not save")
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Len(t, files, 1)
}

func TestResponseSaveFailurePreservesOriginalOutput(t *testing.T) {
	bad := responseImageItem("ig_bad", "invalid-base64")
	good := responseImageItem("ig_good", responseImageFixture)
	body := strings.Replace(answerOnlyResponse, `"output":[`, `"output":[`+bad+","+good+",", 1)
	for _, stream := range []bool{false, true} {
		t.Run(fmt.Sprintf("stream=%v", stream), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !stream {
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for i, item := range []string{bad, good} {
					writeStreamingTextEvent(w, fmt.Sprintf(`{"type":"response.output_item.done","output_index":%d,"item":%s}`, i, item))
				}
				writeStreamingTextEvent(w, `{"type":"response.completed","response":`+body+"}")
			}))
			defer server.Close()
			args := []string{"--format", "json", "responses", "retrieve", "resp_fixture"}
			if stream {
				args = append(args, "--stream=true")
			}
			baseline := runReadableCommand(t, server, args...)
			require.Zero(t, baseline.code, baseline.stderr)
			require.Contains(t, baseline.stdout, "Hello!")
			dir := t.TempDir()
			result := runReadableCommand(t, server, append(args, "--image-output-dir", dir)...)
			require.NotZero(t, result.code)
			require.Contains(t, result.stderr, "Could not save")
			require.Equal(t, baseline.stdout, result.stdout)
			actual, err := os.ReadFile(filepath.Join(dir, "response-image-1.png"))
			require.NoError(t, err)
			require.Equal(t, responseImageFixture, base64.StdEncoding.EncodeToString(actual))
		})
	}
}
