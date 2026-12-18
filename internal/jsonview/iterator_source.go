package jsonview

import "io"

// Erase keeps item retrieval lazy and forwards an optional Close. The shared
// output path needs a JSON value and never reconstructs its original Go type.
func Erase[T any](source Iterator[T]) Iterator[any] {
	if source == nil {
		return nil
	}
	if it, ok := any(source).(Iterator[any]); ok {
		return it
	}
	it := &boxedIterator[T]{Iterator: source}
	if c, ok := source.(io.Closer); ok {
		return struct {
			Iterator[any]
			io.Closer
		}{it, c}
	}
	return it
}

type boxedIterator[T any] struct{ Iterator[T] }

func (it *boxedIterator[T]) Current() any { return it.Iterator.Current() }
