package jsonview

import (
	"errors"
	"io"
	"testing"

	"github.com/stretchr/testify/require"
)

type countedIterator struct {
	advanced, reads int
	err             error
}

func (it *countedIterator) Next() bool {
	it.advanced++
	return it.advanced <= 2
}
func (it *countedIterator) Current() int {
	it.reads++
	return it.advanced
}
func (it *countedIterator) Err() error { return it.err }

type closeableIterator struct {
	countedIterator
	closed int
}

func (it *closeableIterator) Close() error {
	it.closed++
	return io.ErrClosedPipe
}

func TestErasePreservesLazyIterator(t *testing.T) {
	source := &countedIterator{}
	iter := Erase(source)
	require.Zero(t, source.advanced)
	require.True(t, iter.Next())
	require.Zero(t, source.reads)
	require.True(t, iter.Next())
	require.Equal(t, 2, iter.Current())
	require.Equal(t, 1, source.reads)
	require.False(t, iter.Next())
	source.err = errors.New("source")
	require.ErrorIs(t, iter.Err(), source.err)
	_, closeable := iter.(io.Closer)
	require.False(t, closeable)
	require.Same(t, iter, Erase(iter))
	require.Nil(t, Erase[string](nil))
}

func TestEraseForwardsOptionalClose(t *testing.T) {
	source := &closeableIterator{}
	iter := Erase(source)
	require.Zero(t, source.closed)
	closer, ok := iter.(io.Closer)
	require.True(t, ok)
	require.ErrorIs(t, closer.Close(), io.ErrClosedPipe)
	require.Equal(t, 1, source.closed)
	require.Zero(t, source.advanced)
}
