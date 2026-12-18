package app

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/stretchr/testify/require"
)

func TestListPageContinuationObservesOnlyEnvelope(t *testing.T) {
	for _, tc := range []struct {
		body string
		more bool
	}{
		{`{"data":[],"has_more":true}`, true},
		{`{"has_more":true,"data":[{"has_more":false}]}`, true},
		{`{"data":[{"has_more":true}],"has_more":false}`, false},
		{`{"data":[{"has_more":true}],"last_id":"has_more"}`, false},
		{`{"data":[{"id":"\"}has_more\":true"}]}`, false},
		{`{"has_\u006dore": true}`, true},
		{`{"\u0068\u0061\u0073\u005f\u006d\u006f\u0072\u0065":true}`, true},
		{`{"has_more":true,"has_more":false}`, false},
		{`{"` + strings.Repeat("x", 100) + `has_more":true}`, false},
	} {
		// Split at every character, including quotes, escapes and the boolean.
		page := &listPageContinuation{ReadCloser: io.NopCloser(iotest.OneByteReader(strings.NewReader(tc.body)))}
		got, err := io.ReadAll(page)
		require.NoError(t, err)
		require.Equal(t, tc.body, string(got))
		require.Equal(t, tc.more, page.more, tc.body)
	}
}

func TestListPageContinuationChecksInventoryObjects(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		invalid    bool
	}{
		{name: "empty", body: `{"data":[],"has_more":true}`},
		{name: "objects with nested values", body: `{"data":[{"values":[null,false,"},]"]},{}],"has_more":true}`},
		{name: "unrelated nested data", body: `{"metadata":{"data":[0]},"data":[{}],"has_more":true}`},
		{name: "escaped data key", body: `{"\u0064ata":[{},"synthetic-record"]}`, invalid: true},
		{name: "null item", body: `{"data":[null]}`, invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := &listPageContinuation{
				ReadCloser:  io.NopCloser(iotest.OneByteReader(strings.NewReader(tc.body))),
				invalidPage: errMalformedKeyInventoryRecord,
			}
			got, err := io.ReadAll(page)
			if tc.invalid {
				require.ErrorIs(t, err, errMalformedKeyInventoryRecord)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.body, string(got))
			require.True(t, page.more)
		})
	}
}

func TestListPageContinuationRequiresObjectArray(t *testing.T) {
	for _, tc := range []struct {
		body  string
		valid bool
	}{
		{`{"object":"list","data":[]}`, true},
		{`{"error":null,"d\u0061ta":[{"nested":{"data":1},"str":"},\"["}],"other":"data"}`, true},
		{`{"data":[{"error":"an item may have an error","data":[true,[]]}],"has_more":true}`, true},
		{"", false},
		{`null`, false},
		{`[]`, false},
		{`{"nested":{"data":[]}}`, false},
		{`{"data":null}`, false},
		{`{"data":{}}`, false},
		{`{"data":[],"error":{"message":"private"}}`, false},
		{`{"data":[],"has_more":"false"}`, false},
		{`{"data":[],"has_more":true,"has_more":false}`, false},
		{`{"data":[{}],"\u0064ata":[]}`, false},
		{`{"data":[{},[]]}`, false},
		{`{"data":[{"id":"one"},null]}`, false},
		{`{"data":[]}{ "data":[] }`, false},
		{"{\"data\":[]}\x00", false},
		{`{}{"data":[]}`, false},
	} {
		for _, r := range []io.Reader{
			iotest.OneByteReader(strings.NewReader(tc.body)),
			iotest.DataErrReader(strings.NewReader(tc.body)),
		} {
			page := &listPageContinuation{ReadCloser: io.NopCloser(r), invalidPage: errMalformedListPage, checkUTF8: true}
			got, err := io.ReadAll(page)
			if tc.valid {
				require.NoError(t, err, tc.body)
				require.Equal(t, tc.body, string(got))
			} else {
				require.ErrorIs(t, err, errMalformedListPage, tc.body)
			}
		}
	}
}

func BenchmarkListPageContinuationLargeRecord(b *testing.B) {
	body := []byte(`{"data":[{"text":"` + strings.Repeat("x", 8<<20) + `"}],"has_more":true}`)
	b.SetBytes(int64(len(body)))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		page := &listPageContinuation{ReadCloser: io.NopCloser(bytes.NewReader(body)), invalidPage: errMalformedListPage, checkUTF8: true}
		if _, err := io.Copy(io.Discard, page); err != nil || !page.more {
			b.Fatal("incomplete read", err)
		}
	}
}

func TestListPageContinuationUTF8(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		valid       bool
	}{
		{"all widths", "Aé€𐐀�", true},
		{"bad lead", "\xff", false},
		{"orphan continuation", "\x80", false},
		{"bad continuation", "\xf0\x90\x80A", false},
		{"surrogate", "\xed\xa0\x80", false},
		{"overlong", "\xe0\x80\x80", false},
		{"incomplete", "\xf0\x90\x80", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const prefix = `{"data":[{"id":"`
			body := prefix + tc.value + `"}],"has_more":true}`
			check := func(r io.Reader) {
				t.Helper()
				page := &listPageContinuation{ReadCloser: io.NopCloser(r), invalidPage: errMalformedListPage, checkUTF8: true}
				got, err := io.ReadAll(page)
				if !tc.valid {
					require.Error(t, err)
					return
				}
				require.NoError(t, err)
				require.Equal(t, body, string(got))
				require.True(t, page.more)
			}
			check(iotest.OneByteReader(strings.NewReader(body)))
			check(iotest.DataErrReader(strings.NewReader(body)))
			for i := len(prefix); i <= len(prefix)+len(tc.value); i++ {
				check(io.MultiReader(strings.NewReader(body[:i]), strings.NewReader(body[i:])))
			}
		})
	}
}

func TestListPageContinuationTruncatedUTF8(t *testing.T) {
	const body = "{\"data\":[{\"id\":\"\xf0\x90"
	for _, r := range []io.Reader{
		iotest.OneByteReader(strings.NewReader(body)),
		iotest.DataErrReader(strings.NewReader(body)),
	} {
		page := &listPageContinuation{ReadCloser: io.NopCloser(r), invalidPage: errMalformedListPage, checkUTF8: true}
		_, err := io.ReadAll(page)
		var invalid *clioutput.FiniteJSONListError
		require.ErrorAs(t, err, &invalid)
	}
}
