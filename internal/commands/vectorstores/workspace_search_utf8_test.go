package vectorstores

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/openai/openai-go/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSearchPreviewHandlesMalformedUTF8HTTPResponse(t *testing.T) {
	for _, tc := range []struct {
		name    string
		passage string
	}{
		{"continuation_bytes", strings.Repeat("\x80", 4096)},
		{"mixed_prefix", "prefix" + strings.Repeat("\x80", 4096)},
		{"short_malformed", "\x80"},
		{"valid_multibyte", strings.Repeat("界", 4096)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			service := testService(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/vector_stores/vs_synthetic/search", r.URL.Path)
				// Deliberately write raw bytes: json.Marshal would repair malformed UTF-8.
				serviceJSON(w, http.StatusOK, `{"object":"vector_store.search_results.page","data":[{"file_id":"file_synthetic","filename":"synthetic.txt","score":0.9,"content":[{"type":"text","text":"`+tc.passage+`"}]}],"has_more":false}`)
			})
			page, err := service.Search(t.Context(), "vs_synthetic", "synthetic query")
			require.NoError(t, err)
			require.Len(t, page.Results, 1)
			require.Equal(t, tc.passage, page.Results[0].Content[0].Text)
			for _, width := range []int{80, 120} {
				t.Run(fmt.Sprintf("width_%d", width), func(t *testing.T) {
					m := modelForTest(t, modelService{})
					m.store = &openai.VectorStore{ID: "vs_synthetic", Name: "Synthetic"}
					m.enter("home")
					m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
					m.complete(workMessage{kind: "search", search: page})
					require.Equal(t, matchListFocus, m.focus)
					var view string
					require.NotPanics(t, func() { view = m.View().Content })
					require.True(t, utf8.ValidString(view))
					require.Contains(t, view, "synthetic.txt")
					require.Equal(t, tc.passage, m.results[0].Content[0].Text)
					modelKey(m, tea.KeyEnter)
					require.Equal(t, "passage", m.page)
					require.NotPanics(t, func() { m.View() })
				})
			}
		})
	}
}

func TestMatchExcerptMalformedUTF8Boundary(t *testing.T) {
	const width, rows = 8, 2
	const budget = width * rows * utf8.UTFMax
	for _, size := range []int{budget - 1, budget, budget + 1} {
		t.Run(fmt.Sprintf("bytes_%d", size), func(t *testing.T) {
			m := modelForTest(t, modelService{})
			m.results = []openai.VectorStoreSearchResponse{{
				Content: []openai.VectorStoreSearchResponseContent{{Text: strings.Repeat("\x80", size)}},
			}}
			var lines []string
			require.NotPanics(t, func() { lines = m.matchExcerpt(width, rows) })
			require.True(t, utf8.ValidString(strings.Join(lines, "\n")))
			require.LessOrEqual(t, len(lines), rows)
			if size > budget {
				require.Equal(t, []string{"…"}, lines)
			} else {
				require.Contains(t, strings.Join(lines, ""), "\uFFFD")
			}
		})
	}
}
