package app

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestListPagerResizeRendersCachedRecords(t *testing.T) {
	for _, resource := range []struct{ name, input string }{
		{"files", `{"id":"file_first","object":"file","filename":"complete-dataset-filename.jsonl","purpose":"batch","bytes":1024,"status":"processed"}`},
		{"batches", `{"id":"batch_first","object":"batch","status":"completed","request_counts":{"total":12,"completed":12,"failed":0}}`},
		{"admin.organization.projects", `{"id":"proj_first","object":"organization.project","name":"Complete synthetic project name","status":"active"}`},
		{"models", `{"id":"model_first","object":"model","owned_by":"synthetic-owner-name"}`},
	} {
		for _, unfamiliar := range []bool{false, true} {
			name := "known"
			input := resource.input
			if unfamiliar {
				name = "unfamiliar"
				input = `{"id":` + gjson.Parse(input).Get("id").Raw + `,"future_field":{"value":"preserved"}}`
			}
			t.Run(resource.name+"/"+name, func(t *testing.T) {
				var out bytes.Buffer
				var requests atomic.Int32
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				opts := listViewerOptions(ShowJSONOpts{Context: ctx, Stdout: &out,
					Operation: "(resource) " + resource.name + " > (method) list", OutputKind: OutputPageItem})
				pages := [][]gjson.Result{
					{gjson.Parse(input)},
					{gjson.Parse(strings.ReplaceAll(input, "_first", "_second"))},
				}
				presentation := func(items []gjson.Result, width int) string {
					text, table, err := opts.RenderTable(items, width)
					require.NoError(t, err)
					if !table {
						text, err = opts.RenderRecordLabels(items[0], false)
						require.NoError(t, err)
					}
					if opts.Hint != "" && len(opts.Hint) <= width {
						text = strings.TrimSuffix(text, "\n") + "\n" + opts.Hint + "\n"
					}
					return text
				}
				// Fit exactly the longer of the two records and a footer. Space
				// must use cached data before the injected third-request error.
				screen := func(width int) tea.WindowSizeMsg {
					contentWidth := max(1, width-3) // Marker plus the reserved right edge.
					content := presentation(pages[1], contentWidth)
					body := ansi.Hardwrap(strings.TrimSuffix(content, "\n"), contentWidth, true)
					return tea.WindowSizeMsg{Width: width, Height: strings.Count(body, "\n") + 2}
				}
				wide, narrow := screen(120), screen(20)
				failure := errors.New("synthetic next-page failure")
				model := listview.New(opts, func() (listview.Page, error) {
					request := int(requests.Add(1))
					if request <= len(pages) {
						return listview.Page{Items: pages[request-1], More: true}, nil
					}
					return listview.Page{}, failure
				}, func() {}, wide.Width, wide.Height)
				check := func(index, width int) string {
					t.Helper()
					want, err := opts.RenderPage(pages[index], width)
					require.NoError(t, err)
					view := ansi.Strip(model.View().Content)
					footer := strings.LastIndex(view, "\n")
					require.Positive(t, footer, "all records and controls must fit this fixture: %q", view)
					require.Contains(t, view[footer+1:], "q")
					body := view[:footer]
					require.Equal(t, 1, strings.Count(body, "> "), "one marked record")
					body = strings.Replace(body, "> ", "", 1)
					require.Equal(t, strings.Join(strings.Fields(presentation(pages[index], max(1, width-3))), ""), strings.Join(strings.Fields(body), ""),
						"cached records must use the current width")
					for _, line := range strings.Split(view, "\n") {
						require.LessOrEqual(t, ansi.StringWidth(line), width)
					}
					return want
				}
				model.Update(model.Init()())
				check(0, 120)
				_, next := model.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
				require.NotNil(t, next)
				require.IsType(t, tea.QuitMsg{}, next())
				model.Update(model.Init()())
				check(1, 120)
				model.Update(narrow)
				secondNarrow := check(1, 20)
				_, back := model.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
				require.Nil(t, back)
				check(0, 20)
				model.Update(wide)
				firstWide := check(0, 120)
				_, cached := model.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
				require.Nil(t, cached)
				secondWide := check(1, 120)
				require.EqualValues(t, 2, requests.Load(), "resize and cached navigation must not fetch")
				if !unfamiliar {
					require.NotEqual(t, secondNarrow, secondWide, "the fixture must change presentation at narrow width")
				}
				_, next = model.Update(tea.KeyPressMsg{Code: ' ', Text: " "})
				require.NotNil(t, next)
				model.Update(next())
				require.ErrorIs(t, model.Finish(nil, nil), failure)
				require.Equal(t, firstWide+secondWide, out.String(), "later failure must preserve each cached record once")
				require.EqualValues(t, 3, requests.Load())
			})
		}
	}
}
