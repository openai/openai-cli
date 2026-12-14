package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCertificateUploadOutputFailure(t *testing.T) {
	state := &certificateRequest{status: http.StatusOK}
	ctx := context.WithValue(t.Context(), certificateRequestKey{}, state)
	opts := ShowJSONOpts{Context: ctx, OutputKind: OutputResponse, Operation: "(resource) admin.organization.certificates > (method) create"}
	value := gjson.Parse(`{"id":"cert_a\n\u001b[2J","object":"certificate","active":false}`)
	var out bytes.Buffer
	opts.Stdout = &out
	require.NoError(t, ShowJSON(value, opts))
	require.NotContains(t, out.String(), "\x1b")
	require.NotContains(t, out.String(), "cert_a\n")
	opts.Stdout = failOutputWriter{err: io.ErrShortWrite}
	require.ErrorIs(t, ShowJSON(value, opts), io.ErrShortWrite)

	ctx, cancel := context.WithCancel(ctx)
	writer := &cancelOutputWriter{cancel: cancel}
	opts.Context, opts.Stdout = ctx, writer
	require.ErrorIs(t, ShowJSON(value, opts), context.Canceled)
	require.Equal(t, 1, writer.writes)
}

func TestCertificateActivationPartialOutput(t *testing.T) {
	state := &certificateRequest{target: "project proj_demo", status: http.StatusOK}
	var out bytes.Buffer
	opts := ShowJSONOpts{
		Context: context.WithValue(t.Context(), certificateRequestKey{}, state), Stdout: &out,
		Operation: "(resource) admin.organization.projects.certificates > (method) activate", OutputKind: OutputPageItem,
	}
	failure := errors.New("iterator failed")
	iter := &failingOutputIterator{sliceIterator: sliceIterator[string]{items: []string{"cert_first"}}, err: failure}
	require.ErrorIs(t, ShowJSONIterator(iter, -1, opts), failure)
	require.Contains(t, out.String(), "cert_first")
	require.NotContains(t, out.String(), "Activation request")

	opts.Stdout = failOutputWriter{err: io.ErrClosedPipe}
	require.ErrorIs(t, ShowJSONIterator(&sliceIterator[string]{}, -1, opts), io.ErrClosedPipe)
}
