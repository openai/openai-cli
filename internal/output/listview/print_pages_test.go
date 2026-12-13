package listview

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestPrintedListRetainsPageAndOutputFailures(t *testing.T) {
	upstream := errors.New("synthetic pagination failure")
	sink := errors.New("synthetic output failure")
	reader, writer := io.Pipe()
	require.NoError(t, reader.CloseWithError(sink))
	t.Cleanup(func() { _ = writer.Close() })
	opts := Options{
		Context: t.Context(), Stdout: writer, PrintOnly: true,
		RenderTable: func([]gjson.Result, int) (string, bool, error) { return "data\n", true, nil },
	}
	fetches := 0
	err := printPages(opts, 80, func() (Page, error) {
		fetches++
		return Page{Items: []gjson.Result{gjson.Parse("1")}, More: true}, upstream
	})
	require.ErrorIs(t, err, upstream)
	require.ErrorIs(t, err, sink)
	require.Equal(t, 1, fetches)
}

func TestPrintedPagesPreserveRowsBeforeFetchingOrReportingFailure(t *testing.T) {
	var out strings.Builder
	upstream := errors.New("synthetic page failure")
	opts := Options{Context: t.Context(), Stdout: &out, PrintOnly: true,
		ProjectPrintTable: func(items []gjson.Result) (transform.ListTableProjection, error) {
			return transform.ListTableProjection{Headers: []string{"ID", "NAME"}, Rows: [][]string{{items[0].Str, "sample"}}}, nil
		},
		RenderRecordLabels: func(item gjson.Result, _ bool) (string, error) { return "ID: " + item.Str + "\n", nil },
	}
	ids := []string{"short", "longer-second-id", strings.Repeat("x", 85)}
	calls := 0
	err := printPages(opts, 80, func() (Page, error) {
		if calls > 0 {
			require.Equal(t, 1, strings.Count(out.String(), ids[calls-1]), "previous page must reach stdout before the next request")
		}
		item := gjson.Result{Type: gjson.String, Str: ids[calls]}
		calls++
		if calls == len(ids) {
			return Page{Items: []gjson.Result{item}}, upstream
		}
		return Page{Items: []gjson.Result{item}, More: true}, nil
	})
	require.ErrorIs(t, err, upstream)
	require.Equal(t, len(ids), calls)
	text := out.String()
	require.Equal(t, 1, strings.Count(text, "NAME"))
	require.Contains(t, text, "ID: "+ids[2])
	for _, id := range ids {
		require.Equal(t, 1, strings.Count(text, id))
	}
}

func TestPrintedPagesRestartTablesWhenColumnsChange(t *testing.T) {
	pages := []string{
		`{"id":"a","name":"Build"}`,
		`{"id":"b","name":"Deploy","region":"west"}`,
		`{"id":"c","details":{"nested":"keep this"}}`,
		`{"id":"d","name":"Test"}`,
	}
	var out strings.Builder
	opts := Options{Context: t.Context(), Stdout: &out, PrintOnly: true,
		ProjectPrintTable: func(items []gjson.Result) (transform.ListTableProjection, error) {
			return transform.ProjectRecordTable(t.Context(), "", items)
		},
		RenderRecordLabels: func(item gjson.Result, _ bool) (string, error) { return item.Raw + "\n", nil },
	}
	next := 0
	err := printPages(opts, 80, func() (Page, error) {
		record := gjson.Parse(pages[next])
		next++
		return Page{Items: []gjson.Result{record}, More: next < len(pages)}, nil
	})
	require.NoError(t, err)
	require.Regexp(t, `(?s)ID +NAME\na +Build.*ID +NAME +REGION\nb +Deploy +west.*keep this.*ID +NAME\nd +Test`, out.String())
}

func TestPrintedSparsePagesRetainCompactHeading(t *testing.T) {
	for _, width := range []int{80, 120} {
		var out strings.Builder
		opts := Options{Context: t.Context(), Stdout: &out, PrintOnly: true,
			ProjectPrintTable: func(items []gjson.Result) (transform.ListTableProjection, error) {
				return transform.ProjectRecordTable(t.Context(), "(resource) containers > (method) list", items)
			},
			RenderRecordLabels: func(item gjson.Result, _ bool) (string, error) { return item.Raw, nil },
		}
		ids := []string{"cntr_first", "cntr_second", "cntr_third"}
		next := 0
		err := printPages(opts, width, func() (Page, error) {
			reference := strings.Repeat("r", 150)
			if next == 2 {
				reference = "west" // This page fits in full, even after a compact page.
			}
			row := gjson.Parse(`{"id":"` + ids[next] + `","name":null,"external_reference":"` + reference + `"}`)
			next++
			return Page{Items: []gjson.Result{row}, More: next < len(ids)}, nil
		})
		require.NoError(t, err)
		require.Equal(t, 1, strings.Count(out.String(), "STATUS"), "width %d", width)
		require.Regexp(t, `EXTERNAL REFERENCE\ncntr_third +null +west`, out.String())
		require.Regexp(t, `(?s)ID +NAME +STATUS\ncntr_first +- +-\ncntr_second +- +-\n`, out.String())
	}
}
