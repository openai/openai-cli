package vectorstores

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func reviewLocalFiles(t *testing.T, handler http.HandlerFunc) *workspace {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"a.txt", "b notes.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(name), 0600))
	}
	m := managementModel(t, handler)
	m.directory = root
	m.enter("upload")
	modelKey(m, tea.KeyTab)
	modelComplete(t, m, modelKey(m, tea.KeyEnter))
	modelKey(m, tea.KeySpace)
	modelKey(m, tea.KeyDown)
	modelKey(m, tea.KeySpace)
	modelKey(m, tea.KeyEnter)
	require.Equal(t, "upload-review", m.page)
	require.False(t, m.busy)
	return m
}

func TestMultiUploadResume(t *testing.T) {
	for _, failure := range []string{"second upload", "indexing", "stop after upload"} {
		t.Run(failure, func(t *testing.T) {
			var requests []string
			retried := false
			m := reviewLocalFiles(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				switch r.URL.Path {
				case "/files":
					file, header, err := r.FormFile("file")
					if !assert.NoError(t, err) {
						return
					}
					defer file.Close()
					data, err := io.ReadAll(file)
					assert.NoError(t, err)
					assert.Equal(t, header.Filename, string(data))
					assert.Equal(t, "assistants", r.FormValue("purpose"))
					requests = append(requests, header.Filename)
					if failure == "second upload" && len(requests) == 2 {
						serviceJSON(w, 429, `{"error":{"message":"busy"}}`)
						return
					}
					serviceJSON(w, 200, fmt.Sprintf(`{"id":"file_%c","filename":%q}`, data[0], header.Filename))
				case "/vector_stores/vs_demo/file_batches":
					requests = append(requests, "index")
					body, err := io.ReadAll(r.Body)
					assert.NoError(t, err)
					assert.JSONEq(t, `{"file_ids":["file_a","file_b"],"attributes":{"kind":"policy"},"chunking_strategy":{"type":"auto"}}`, string(body))
					if failure == "indexing" && len(requests) == 3 {
						serviceJSON(w, 400, `{"error":{"message":"rejected"}}`)
						return
					}
					serviceJSON(w, 200, `{"id":"batch_1","vector_store_id":"vs_demo","status":"in_progress"}`)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
				}
			})
			m.attachOptions = AttachOptions{Attributes: map[string]any{"kind": "policy"}, Chunking: map[string]any{"type": "auto"}}
			m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
			view := ansi.Strip(m.View().Content)
			require.Contains(t, view, "Upload 2 files")
			require.Contains(t, view, "Enter upload")
			require.Contains(t, view, "a.txt")
			modelKey(m, tea.KeyDown)
			require.Contains(t, ansi.Strip(m.View().Content), "b notes.txt")
			require.Empty(t, requests)
			_, held := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter, IsRepeat: true})
			require.Nil(t, held)
			require.False(t, m.busy)
			cmd := modelKey(m, tea.KeyEnter)
			for step := 0; cmd != nil && step < 6; step++ {
				require.Nil(t, modelKey(m, tea.KeyEnter))
				msg := cmd()
				if failure == "stop after upload" && step == 1 {
					modelKey(m, tea.KeyEsc)
				}
				_, cmd = m.Update(msg)
				if m.paused {
					require.False(t, retried)
					require.Nil(t, cmd)
					require.Nil(t, modelKey(m, tea.KeyDown))
					require.Nil(t, modelKey(m, tea.KeyEnter))
					require.Contains(t, ansi.Strip(m.View().Content), "r resume")
					retried = true
					cmd = modelKey(m, 'r')
				}
			}
			require.True(t, retried)
			require.Equal(t, "batch", m.page)
			require.Equal(t, "batch_1", m.batch.ID)
			require.Empty(t, m.selectedPaths)
			require.Empty(t, m.selectedInfo)
			require.Empty(t, m.uploadedIDs)
			require.Empty(t, m.attachOptions)
			require.NoError(t, m.lastErr)
			expected := []string{"a.txt", "b notes.txt", "index"}
			if failure == "second upload" {
				expected = []string{"a.txt", "b notes.txt", "b notes.txt", "index"}
			}
			if failure == "indexing" {
				expected = append(expected, "index")
			}
			require.Equal(t, expected, requests)
		})
	}
}

func TestMultiUploadUnconfirmedWrite(t *testing.T) {
	for _, failBatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("batch=%t", failBatch), func(t *testing.T) {
			calls := 0
			m := reviewLocalFiles(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if r.URL.Path == "/files" {
					_, _ = io.Copy(io.Discard, r.Body)
					if failBatch {
						serviceJSON(w, 200, fmt.Sprintf(`{"id":"file_%d"}`, calls))
						return
					}
					serviceJSON(w, 500, `{"error":{"message":"unknown"}}`)
					return
				}
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				serviceJSON(w, 200, `{"id":"batch_wrong","vector_store_id":"vs_other"}`)
			})
			cmd := modelKey(m, tea.KeyEnter)
			for cmd != nil {
				cmd = modelComplete(t, m, cmd)
			}
			require.True(t, m.uncertain)
			require.Contains(t, m.note, "unconfirmed")
			m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
			if failBatch {
				require.Contains(t, ansi.Strip(m.View().Content), "Check store files.")
			} else {
				require.Contains(t, ansi.Strip(m.View().Content), "Check project Files.")
			}
			require.NotContains(t, m.View().Content, "r resume")
			for _, key := range []rune{tea.KeyUp, 'r', tea.KeyEnter} {
				require.Nil(t, modelKey(m, key))
			}
			if failBatch {
				require.Equal(t, 3, calls)
			} else {
				require.Equal(t, 1, calls)
			}
			modelKey(m, tea.KeyEsc)
			require.Equal(t, "upload", m.page)
			require.Empty(t, m.uploadSelection)
		})
	}
}

func TestMultiUploadReviewAndReplacement(t *testing.T) {
	m := reviewLocalFiles(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected remote write")
		w.WriteHeader(400)
	})
	modelKey(m, tea.KeyEsc)
	require.Equal(t, "browse", m.page)
	require.Len(t, m.selectedPaths, 2)
	modelKey(m, tea.KeyEnter)
	path := m.selectedPaths[0]
	require.NoError(t, os.Rename(path, path+".old"))
	require.NoError(t, os.WriteFile(path, []byte("other"), 0600))
	require.Nil(t, modelComplete(t, m, modelKey(m, tea.KeyEnter)))
	require.Contains(t, m.note, "File changed")
	require.NotContains(t, m.View().Content, "r resume")
	require.Nil(t, modelKey(m, 'r'))
	modelKey(m, tea.KeyEsc)
	modelKey(m, tea.KeyEsc)
	require.Empty(t, m.uploadSelection)
	require.Equal(t, "upload", m.page)
}

func TestMultiUploadInvalidReceipt(t *testing.T) {
	for _, id := range []string{"file_a", "  ", ""} {
		m := modelForTest(t, modelService{})
		m.page = "upload-review"
		m.uploadedIDs = []string{"file_a"}
		m.selectedPaths = []string{"a", "b"}
		msg := workMessage{kind: "batch-upload", file: &openai.FileObject{ID: id}}
		require.Nil(t, m.complete(msg))
		require.Equal(t, []string{"file_a"}, m.uploadedIDs)
		require.True(t, m.uncertain)
		require.Nil(t, modelKey(m, 'r'))
	}
}
