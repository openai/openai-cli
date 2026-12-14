package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

type cancelOnWrite struct {
	bytes.Buffer
	cancel context.CancelFunc
}

func (w *cancelOnWrite) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	w.cancel()
	return n, err
}

func TestCancelDuringReportWrite(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		calls.Add(1)
		_, _ = io.WriteString(w, `{"object":"list","data":[],"has_more":false}`)
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := &cancelOnWrite{cancel: cancel}
	err := runFileExport(t, ctx, server.Client(), server.URL+"/", out)
	if calls.Load() != 1 || out.Len() == 0 {
		t.Fatalf("fixture not exercised: calls=%d bytes=%d err=%v report=%s", calls.Load(), out.Len(), err, out.String())
	}
	if err == nil {
		t.Fatal("returned success after cancellation during output")
	}
}

func TestInvalidLargePagePreservesPrior(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/files" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"file","id":"file_a"}],"has_more":true,"last_id":"file_a"}`)
			return
		}
		_, _ = io.WriteString(w, `{"object":"list","data":[{"object":"file","id":"file_b","ignored":"`+strings.Repeat("x", 4<<20)+`"}],"has_more":false,"has_more":true}`)
	}))
	defer server.Close()
	var out bytes.Buffer
	err := runFileExport(t, context.Background(), server.Client(), server.URL+"/", &out)
	var got report
	if decodeErr := json.Unmarshal(out.Bytes(), &got); decodeErr != nil {
		t.Fatalf("invalid report: %v", decodeErr)
	}
	files := selectedResult(t, got, "files")
	if err == nil || calls.Load() != 2 || got.Complete || files.Complete || files.Status != "invalid_page" || files.Pages != 1 || len(files.Items) != 1 {
		t.Fatalf("expected invalid second page: calls=%d complete=%v family=%+v err=%v", calls.Load(), got.Complete, files, err)
	}
}
