package vectorstores

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func copySource(total int) string {
	return fmt.Sprintf(`{"id":"vs_source","name":"original","metadata":{},"status":"completed","file_counts":{"total":%d,"completed":%d}}`, total, total)
}

const (
	copyTarget = `{"id":"vs_target","name":"copy","metadata":{},"status":"completed","file_counts":{"total":0,"completed":0}}`
	copyChunk  = `{"type":"static","static":{"max_chunk_size_tokens":800,"chunk_overlap_tokens":0}}`
	copyFile   = `{"id":"file-first","vector_store_id":"vs_source","status":"completed","attributes":{"x":9007199254740993,"visible":false},"chunking_strategy":` + copyChunk + `}`
	copyFiles  = `{"data":[` + copyFile + `],"has_more":false}`
)

func TestDuplicateStorePreservesSettingsAndAttachments(t *testing.T) {
	settings := `"metadata":{"team":"support"},"description":"policy docs","expires_after":{"anchor":"last_active_at","days":7}`
	second := strings.NewReplacer("file-first", "file_second", "9007199254740993", "1.25", "800", "1600").Replace(copyFile)
	var posts atomic.Int32
	s := testService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /vector_stores/vs_source":
			serviceJSON(w, 200, strings.Replace(copySource(2), `"metadata":{}`, settings, 1))
		case "GET /vector_stores/vs_source/files":
			if r.URL.Query().Get("after") == "" {
				serviceJSON(w, 200, strings.Replace(copyFiles, `"has_more":false`, `"has_more":true`, 1))
			} else {
				assert.Equal(t, "file-first", r.URL.Query().Get("after"))
				serviceJSON(w, 200, `{"data":[`+second+`],"has_more":false}`)
			}
		case "POST /vector_stores":
			posts.Add(1)
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.JSONEq(t, `{"name":"copy",`+settings+`}`, string(body))
			serviceJSON(w, 200, strings.Replace(copyTarget, `"metadata":{}`, settings, 1))
		case "POST /vector_stores/vs_target/file_batches":
			posts.Add(1)
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Contains(t, string(body), "9007199254740993")
			assert.JSONEq(t, `{"files":[{"file_id":"file-first","attributes":{"x":9007199254740993,"visible":false},"chunking_strategy":`+copyChunk+`},{"file_id":"file_second","attributes":{"x":1.25,"visible":false},"chunking_strategy":`+strings.Replace(copyChunk, "800", "1600", 1)+`}]}`, string(body))
			serviceJSON(w, 200, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"in_progress","file_counts":{"total":2,"completed":0,"in_progress":2,"cancelled":0,"failed":0}}`)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			serviceJSON(w, 400, `{}`)
		}
	})
	dst, err := DuplicateStore(t.Context(), s, "vs_source", "copy")
	require.NoError(t, err)
	require.Equal(t, "vs_target", dst.ID)
	assert.JSONEq(t, strings.Replace(copyTarget, `"metadata":{}`, settings, 1), dst.RawJSON())
	assert.EqualValues(t, 2, posts.Load())
}

func TestDuplicateStoreRejectsIncompleteSourceBeforeWriting(t *testing.T) {
	for name, tc := range map[string]struct{ source, files string }{
		"ambiguous source":       {strings.Replace(copySource(1), `"id":"vs_source"`, `"id":"vs_source","id":"vs_other"`, 1), copyFiles},
		"ambiguous source count": {strings.Replace(copySource(1), `"total":1`, `"total":1,"total":2`, 1), copyFiles},
		"store with error":       {strings.Replace(copySource(1), `"id":`, `"error":{},"id":`, 1), copyFiles},
		"file list with error":   {copySource(1), strings.Replace(copyFiles, `"data":`, `"error":{},"data":`, 1)},
		"ambiguous file page":    {copySource(1), strings.Replace(copyFiles, `"has_more":false`, `"has_more":false,"data":[]`, 1)},
		"ambiguous file ID":      {copySource(1), strings.Replace(copyFiles, `"id":"file-first"`, `"id":"file-first","id":"file-other"`, 1)},
		"ambiguous attributes":   {copySource(1), strings.Replace(copyFiles, `"visible":false`, `"visible":false,"visible":true`, 1)},
		"missing status":         {`{"id":"vs_source"}`, copyFiles},
		"expired":                {strings.Replace(copySource(1), `"completed"`, `"expired"`, 1), copyFiles},
		"malformed metadata":     {strings.Replace(copySource(1), "{}", `{"bad":false}`, 1), copyFiles},
		"invalid expiration":     {strings.Replace(copySource(1), `"metadata":{}`, `"metadata":{},"expires_after":{"anchor":"last_active_at","days":366}`, 1), copyFiles},
		"missing attachment":     {copySource(2), copyFiles},
		"duplicate attachment":   {copySource(2), strings.Replace(copyFiles, copyFile, copyFile+","+copyFile, 1)},
		"repeated page":          {copySource(2), strings.Replace(copyFiles, `"has_more":false`, `"has_more":true`, 1)},
		"inconsistent cursor":    {copySource(1), strings.Replace(copyFiles, `"has_more":false`, `"has_more":true,"last_id":"file-other"`, 1)},
		"unindexed file":         {copySource(1), strings.Replace(copyFiles, "completed", "failed", 1)},
		"other store":            {copySource(1), strings.Replace(copyFiles, "vs_source", "vs_other", 1)},
		"unknown strategy":       {copySource(1), strings.Replace(copyFiles, copyChunk, `{"type":"other"}`, 1)},
		"missing strategy":       {copySource(1), strings.Replace(copyFiles, copyChunk, "null", 1)},
		"invalid attributes":     {copySource(1), strings.Replace(copyFiles, "9007199254740993", "[]", 1)},
		"changed source":         {copySource(1), copyFiles},
	} {
		t.Run(name, func(t *testing.T) {
			var reads atomic.Int32
			s := testService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /vector_stores/vs_source":
					if reads.Add(1) > 1 && name == "changed source" {
						serviceJSON(w, 200, copySource(2))
						return
					}
					serviceJSON(w, 200, tc.source)
				case "GET /vector_stores/vs_source/files":
					serviceJSON(w, 200, tc.files)
				default:
					t.Errorf("unexpected mutation: %s %s", r.Method, r.URL.Path)
					serviceJSON(w, 400, `{}`)
				}
			})
			dst, err := DuplicateStore(t.Context(), s, "vs_source", "copy")
			assert.Error(t, err)
			assert.Nil(t, dst)
		})
	}
}

func TestDuplicateStoreMutationRecovery(t *testing.T) {
	for _, tc := range []struct {
		name   string
		create string
		batch  string
		known  bool
	}{
		{"ambiguous destination", strings.Replace(copyTarget, `"id":"vs_target"`, `"id":"vs_existing","i\u0064":"vs_target"`, 1), "", false},
		{"ambiguous batch count", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"completed","file_counts":{"total":1,"completed":1,"failed":0,"failed":1,"cancelled":0,"in_progress":0}}`, true},
		{"ambiguous batch owner", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","vector_store_id":"vs_other","status":"completed","file_counts":{"total":1,"completed":1,"failed":0,"cancelled":0,"in_progress":0}}`, true},
		{"create failed", "", "", false},
		{"source ID reused", copySource(1), "", false},
		{"batch failed", copyTarget, "", true},
		{"missing completed files", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"completed","file_counts":{"total":1,"completed":0,"failed":0,"cancelled":0,"in_progress":0}}`, true},
		{"failed files", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"completed","file_counts":{"total":1,"completed":1,"failed":1,"cancelled":0,"in_progress":0}}`, true},
		{"unexpected files", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"in_progress","file_counts":{"total":1,"completed":1,"failed":0,"cancelled":0,"in_progress":1}}`, true},
		{"batch incomplete", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"in_progress","file_counts":{"total":0}}`, true},
		{"batch wrong store", copyTarget, `{"id":"vsfb_1","vector_store_id":"vs_wrong","status":"completed","file_counts":{"total":1}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var creates, batches atomic.Int32
			s := testService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /vector_stores/vs_source":
					serviceJSON(w, 200, copySource(1))
					return
				case "GET /vector_stores/vs_source/files":
					serviceJSON(w, 200, copyFiles)
					return
				case "POST /vector_stores":
					creates.Add(1)
					if tc.create != "" {
						serviceJSON(w, 200, tc.create)
						return
					}
				case "POST /vector_stores/vs_target/file_batches":
					batches.Add(1)
					if tc.batch != "" {
						serviceJSON(w, 200, tc.batch)
						return
					}
				default:
					t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
				}
				serviceJSON(w, 500, `{"error":{"message":"synthetic-private-message"}}`)
			})
			dst, err := DuplicateStore(t.Context(), s, "vs_source", "copy")
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "synthetic-private-message")
			assert.EqualValues(t, 1, creates.Load())
			if tc.known {
				require.NotNil(t, dst)
				assert.Contains(t, err.Error(), dst.ID)
				assert.EqualValues(t, 1, batches.Load())
			} else {
				assert.Nil(t, dst)
				assert.Zero(t, batches.Load())
			}
		})
	}
}

func TestDuplicateStoreBatchBoundaryAndCancellation(t *testing.T) {
	var creates, batches atomic.Int32
	s := testService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /vector_stores/vs_source":
			serviceJSON(w, 200, copySource(2001))
		case "GET /vector_stores/vs_source/files":
			var files []string
			for i := 0; i < 2001; i++ {
				files = append(files, strings.Replace(copyFile, "file-first", fmt.Sprintf("file-%d", i), 1))
			}
			serviceJSON(w, 200, `{"data":[`+strings.Join(files, ",")+`],"has_more":false}`)
		case "POST /vector_stores":
			creates.Add(1)
			serviceJSON(w, 200, copyTarget)
		case "POST /vector_stores/vs_target/file_batches":
			var body struct {
				Files []duplicateFile `json:"files"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			if batches.Add(1) == 1 {
				assert.Len(t, body.Files, 2000)
				serviceJSON(w, 200, `{"id":"vsfb_1","vector_store_id":"vs_target","status":"in_progress","file_counts":{"total":2000,"completed":0,"in_progress":2000,"cancelled":0,"failed":0}}`)
			} else {
				if assert.Len(t, body.Files, 1) {
					assert.Equal(t, "file-2000", body.Files[0].FileID)
				}
				serviceJSON(w, 400, `{}`)
			}
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := DuplicateStore(ctx, s, "vs_source", "copy")
	require.ErrorIs(t, err, context.Canceled)
	dst, err := DuplicateStore(t.Context(), s, "vs_source", "copy")
	require.ErrorContains(t, err, "vs_target")
	require.NotNil(t, dst)
	assert.EqualValues(t, 1, creates.Load())
	assert.EqualValues(t, 2, batches.Load())
}

func TestDuplicateStoreRejectsDestinationDrift(t *testing.T) {
	const settings = `"metadata":{},"description":"support","expires_after":{"anchor":"last_active_at","days":7}`
	for _, tc := range []struct{ from, to string }{
		{"last_active_at", "unknown"},
		{`"support"`, `"another description"`},
		{`"support"`, "null"},
		{`"total":0`, `"total":1`},
		{`"total":0`, `"total":"0"`},
		{`"total":0`, `"other":0`},
		{`"completed":0`, `"completed":3`},
		{`"status":"completed"`, `"status":"failed"`},
		{`"status":"completed"`, `"other":"completed"`},
	} {
		t.Run(tc.to, func(t *testing.T) {
			s := testService(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET /vector_stores/vs_source":
					serviceJSON(w, 200, strings.Replace(copySource(1), `"metadata":{}`, settings, 1))
				case "GET /vector_stores/vs_source/files":
					serviceJSON(w, 200, copyFiles)
				case "POST /vector_stores":
					withSettings := strings.Replace(copyTarget, `"metadata":{}`, settings, 1)
					serviceJSON(w, 200, strings.Replace(withSettings, tc.from, tc.to, 1))
				default:
					t.Error("submitted files before confirming store settings")
					serviceJSON(w, 400, `{}`)
				}
			})
			dst, err := DuplicateStore(t.Context(), s, "vs_source", "copy")
			require.ErrorContains(t, err, "vs_target")
			require.NotNil(t, dst)
			assert.Equal(t, "vs_target", dst.ID)
		})
	}
}
