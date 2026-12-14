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
			require.Contains(t, view, "y upload")
			require.Contains(t, view, "a.txt")
			modelKey(m, tea.KeyDown)
			require.Contains(t, ansi.Strip(m.View().Content), "b notes.txt")
			require.Empty(t, requests)
			require.Nil(t, modelKey(m, tea.KeyEnter))
			for _, key := range []tea.KeyPressMsg{
				{Code: 'y', IsRepeat: true},
				{Code: 'y', Mod: tea.ModCtrl, Text: "y"},
				{Code: 'y', Mod: tea.ModAlt, Text: "y"},
			} {
				_, start := m.Update(key)
				require.Nil(t, start, key.Keystroke())
			}
			require.False(t, m.busy)
			cmd := modelKey(m, 'y')
			for step := 0; cmd != nil && step < 6; step++ {
				require.Nil(t, modelKey(m, 'y'))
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
					require.Nil(t, modelKey(m, 'y'))
					require.Contains(t, ansi.Strip(m.View().Content), "r resume")
					_, retry := m.Update(tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl, Text: "r"})
					require.Nil(t, retry)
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
			cmd := modelKey(m, 'y')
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
			for _, key := range []rune{tea.KeyUp, 'r', 'y', tea.KeyEnter} {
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
	require.Nil(t, modelComplete(t, m, modelKey(m, 'y')))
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
		m.receivedIDs = map[string]bool{"file_a": true}
		m.selectedPaths = []string{"a", "b"}
		msg := workMessage{kind: "batch-upload", file: &openai.FileObject{ID: id}}
		require.Nil(t, m.complete(msg))
		require.Equal(t, []string{"file_a"}, m.uploadedIDs)
		require.True(t, m.uncertain)
		require.Nil(t, modelKey(m, 'r'))
	}
}

// Start with confirmed Files receipts so these tests exercise the SDK batch requests
// without thousands of HTTP uploads. The picker and multipart tests cover those steps.
func TestMultiUploadBatchBoundaries(t *testing.T) {
	for _, n := range []int{1999, 2000, 2001, 4000, 4001} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			var sizes []int
			var received []string
			m := managementModel(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/vector_stores/vs_demo/file_batches", r.URL.Path)
				var body struct {
					IDs        []string       `json:"file_ids"`
					Attributes map[string]any `json:"attributes"`
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Equal(t, "policy", body.Attributes["kind"])
				received = append(received, body.IDs...)
				sizes = append(sizes, len(body.IDs))
				serviceJSON(w, 200, fmt.Sprintf(`{"id":"batch_%d","vector_store_id":"vs_demo","status":"in_progress"}`, len(sizes)))
			})
			ids := make([]string, n)
			for i := range ids {
				ids[i] = fmt.Sprintf("file_%d", i)
			}
			m.enter("upload-review")
			m.uploadedIDs = ids
			m.selectedPaths = make([]string, n)
			m.attachOptions = AttachOptions{Attributes: map[string]any{"kind": "policy"}}
			cmd := modelKey(m, 'y')
			for cmd != nil {
				cmd = modelComplete(t, m, cmd)
			}
			require.Equal(t, ids, received)
			expected := []int{}
			for remaining := n; remaining > 0; remaining -= 2000 {
				expected = append(expected, min(remaining, 2000))
			}
			require.Equal(t, expected, sizes)
			require.Empty(t, m.uploadSelection)
			if n <= 2000 {
				require.Equal(t, "batch", m.page)
				return
			}
			require.Equal(t, "upload-batches", m.page)
			require.Contains(t, ansi.Strip(m.View().Content), "Indexing batches")
			modelKey(m, tea.KeyDown)
			modelKey(m, tea.KeyEnter)
			require.Equal(t, "batch_2", m.batch.ID)
			modelKey(m, tea.KeyEsc)
			require.Equal(t, "upload-batches", m.page)
			require.Equal(t, 1, m.selected)
			modelKey(m, tea.KeyEsc)
			require.Equal(t, "manage", m.page)
			require.Empty(t, m.uploadBatches)
		})
	}
}

func TestMultiUploadPreservesConfirmedBatches(t *testing.T) {
	for _, mode := range []string{"rejection", "cancellation", "duplicate receipt", "unknown"} {
		t.Run(mode, func(t *testing.T) {
			var requests []int
			m := managementModel(t, func(w http.ResponseWriter, r *http.Request) {
				var body struct {
					IDs []string `json:"file_ids"`
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				requests = append(requests, len(body.IDs))
				id := "batch_first"
				if len(requests) > 1 {
					id = "batch_last"
					if len(requests) == 2 {
						switch mode {
						case "rejection":
							serviceJSON(w, 429, `{"error":{"message":"busy"}}`)
							return
						case "unknown":
							serviceJSON(w, 500, `{"error":{"message":"unknown"}}`)
							return
						case "duplicate receipt":
							id = "batch_first"
						}
					}
				}
				serviceJSON(w, 200, fmt.Sprintf(`{"id":%q,"vector_store_id":"vs_demo","status":"in_progress"}`, id))
			})
			m.Update(tea.WindowSizeMsg{Width: 40, Height: 12})
			m.enter("upload-review")
			m.selectedPaths = make([]string, 2001)
			for i := range m.selectedPaths {
				m.uploadedIDs = append(m.uploadedIDs, fmt.Sprintf("file_%d", i))
			}
			first := modelKey(m, 'y')()
			if mode == "cancellation" {
				modelKey(m, tea.KeyEsc)
			}
			_, cmd := m.Update(first)
			if mode != "cancellation" {
				cmd = modelComplete(t, m, cmd)
			}
			require.Nil(t, cmd)
			require.True(t, m.paused)
			require.Len(t, m.uploadBatches, 1)
			require.Contains(t, ansi.Strip(m.View().Content), "1 of 2 batches submitted")
			require.Nil(t, modelKey(m, tea.KeyEnter))
			if mode == "duplicate receipt" || mode == "unknown" {
				require.Nil(t, modelKey(m, 'r'))
				modelKey(m, tea.KeyEsc)
				require.Contains(t, ansi.Strip(m.View().Content), "Check store files before retrying.")
				require.Len(t, m.uploadBatches, 1)
			} else {
				require.Nil(t, modelComplete(t, m, modelKey(m, 'r')))
				require.Len(t, m.uploadBatches, 2)
			}
			require.Equal(t, "upload-batches", m.page)
			require.Equal(t, "batch_first", m.uploadBatches[0].ID)
			if mode == "rejection" {
				require.Equal(t, []int{2000, 1, 1}, requests)
			} else {
				require.Equal(t, []int{2000, 1}, requests)
			}
		})
	}
}
