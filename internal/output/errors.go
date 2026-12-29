package output

import (
	"io"
	"syscall"
)

// DiagnosticError identifies failures that belong to stderr, even inside stdout's stream lifecycle.
type DiagnosticError struct{ Err error }

func (e *DiagnosticError) Error() string { return e.Err.Error() }
func (e *DiagnosticError) Unwrap() error { return e.Err }

// WriteError identifies failures from the output sink, rather than from
// the iterator, transport, or formatter producing the output.
type WriteError struct{ Err error }

func (e *WriteError) Error() string { return e.Err.Error() }
func (e *WriteError) Unwrap() error { return e.Err }

// IsBrokenPipe reports whether every cause is a broken output pipe, excluding
// diagnostic writes and upstream failures.
func IsBrokenPipe(err error) bool {
	return isBrokenPipe(err, false)
}

// A sink can itself return a joined error. Carry the write marker down each
// branch and check the individual causes, even below a WriteError.
func isBrokenPipe(err error, fromSink bool) bool {
	switch e := err.(type) {
	case *DiagnosticError:
		return false
	case *WriteError:
		return isBrokenPipe(e.Err, true)
	case interface{ Unwrap() []error }:
		causes := e.Unwrap()
		for _, cause := range causes {
			if !isBrokenPipe(cause, fromSink) {
				return false
			}
		}
		return len(causes) > 0
	case interface{ Unwrap() error }:
		return isBrokenPipe(e.Unwrap(), fromSink)
	case syscall.Errno:
		return fromSink && isPipeErrno(e)
	default:
		return fromSink && err == io.ErrClosedPipe
	}
}
