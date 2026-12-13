package requestflag

import (
	"reflect"
	"slices"
)

// CompletionDeclaration reports the flag's choices without reading or changing parser state.
// Outer slice flags consume one element per occurrence. Inner flags consume a complete value.
func (f *Flag[T]) CompletionDeclaration() (CompletionSpec, bool) {
	spec := f.Completion
	spec.Values = slices.Clone(spec.Values)
	return spec, reflect.TypeFor[T]().Kind() == reflect.Slice
}

func (f *InnerFlag[T]) CompletionDeclaration() (CompletionSpec, bool) {
	spec := f.Completion
	spec.Values = slices.Clone(spec.Values)
	return spec, false
}
