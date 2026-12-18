package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func observedResponse(t testing.TB, ctx context.Context, status int, r io.Reader) io.ReadCloser {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://example.invalid/", nil)
	require.NoError(t, err)
	res, err := observeResponseBounds(req, func(*http.Request) (*http.Response, error) {
		return &http.Response{Body: io.NopCloser(r), StatusCode: status}, nil
	})
	require.NoError(t, err)
	return res.Body
}

func TestResponseJSONBoundaries(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{" \r\n\ttrue ", true},
		{"\r\n null\t", true},
		{"\r\n [0,1,2]\t", true},
		{"\n -1.2e-3 ", true},
		{` "hello 世界!" `, true},
		{"", false},
		{" \t ", false},
		{"{", false},
		{"\x00true", false},
		{"\n\v{}", false},
		{"true\x00", false},
		{`1 true`, false},
		{`"hello" 2`, false},
		{"0\t \xff", false},
		{"\"\xff\"", false},
	} {
		for _, r := range []io.Reader{
			iotest.OneByteReader(strings.NewReader(tc.raw)),
			iotest.DataErrReader(strings.NewReader(tc.raw)),
		} {
			ctx := withResponseBounds(t.Context())
			body := observedResponse(t, ctx, http.StatusOK, r)
			raw, err := io.ReadAll(body)
			require.NoError(t, err)
			require.NoError(t, body.Close())
			require.Equal(t, tc.raw, string(raw))
			err = validateResponseJSON(gjson.ParseBytes(raw), ShowJSONOpts{Context: ctx, OutputKind: OutputResponse})
			require.Equal(t, tc.valid, err == nil, "%q: %v", tc.raw, err)
		}
	}
}

func TestResponseJSONScope(t *testing.T) {
	ctx := withResponseBounds(t.Context())
	opts := ShowJSONOpts{Context: ctx, OutputKind: OutputResponse}
	read := func(ctx context.Context, status int, raw string) {
		body := observedResponse(t, ctx, status, strings.NewReader(raw))
		_, err := io.ReadAll(body)
		require.NoError(t, err)
		require.NoError(t, body.Close())
	}
	read(ctx, 200, "true false")
	require.Error(t, validateResponseJSON(gjson.Parse("true false"), opts))
	read(withResponseBounds(ctx), 200, "true")
	read(ctx, 500, "true")
	require.NoError(t, observedResponse(t, ctx, 200, strings.NewReader("true")).Close())
	require.Error(t, validateResponseJSON(gjson.Parse("true false"), opts))
	read(ctx, 200, "true")
	require.NoError(t, validateResponseJSON(gjson.Parse("true"), opts))
	read(ctx, 204, "")
	require.NoError(t, validateResponseJSON(gjson.Result{}, opts))
	// A transport failure is preserved and never publishes a partial body.
	failure := errors.New("transport failure")
	body := observedResponse(t, ctx, 200, iotest.ErrReader(failure))
	_, err := io.ReadAll(body)
	require.ErrorIs(t, err, failure)
	require.NoError(t, body.Close())
	require.NoError(t, validateResponseJSON(gjson.Result{}, opts))
}

func TestResponseJSONDeepValues(t *testing.T) {
	const depth = 5100
	open := strings.Repeat(`{"value":[`, depth)
	closing := strings.Repeat("]}", depth)
	// Preserve duplicate keys and numbers outside float64's range.
	raw := open + `{"x":1e9999,"x":null}` + closing
	require.True(t, validResponseValue(t.Context(), raw+" \t\r\n"))
	for _, malformed := range []string{
		raw[:len(raw)-1], raw + "[]", raw + "\x00", open + "}" + closing,
		open + "1, " + closing, open + "1 2" + closing, open + `{"x" 1}` + closing,
		open + `{"x":1,}` + closing, open + `"\q"` + closing, open + "01" + closing,
	} {
		require.False(t, validResponseValue(t.Context(), malformed))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.False(t, validResponseValue(ctx, raw))
}

func BenchmarkResponseJSON(b *testing.B) {
	raw := []byte(`{"data":"` + strings.Repeat("x", 8<<20) + `"}`)
	ctx := withResponseBounds(b.Context())
	opts := ShowJSONOpts{Context: ctx, OutputKind: OutputResponse}
	body := observedResponse(b, ctx, 200, strings.NewReader(string(raw)))
	_, err := io.Copy(io.Discard, body)
	require.NoError(b, err)
	require.NoError(b, body.Close())
	for _, name := range []string{"parse", "parse and validate"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				res := gjson.ParseBytes(raw)
				if name != "parse" {
					if err := validateResponseJSON(res, opts); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
