package images

import (
	"errors"
	"os"
	"sync"

	"github.com/muesli/cancelreader"
	"golang.org/x/sys/unix"
)

// Darwin can return EV_ERROR for an EVFILT_READ registration on /dev/tty.
// cancelreader v0.2.2 treats that as readiness when the inherited file is
// named /dev/stdin. Use select on the viewer's actual input and a wake pipe.
func newInteractiveImageReader(input *os.File) (cancelreader.CancelReader, error) {
	wake, stop, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	if input.Fd() >= unix.FD_SETSIZE || wake.Fd() >= unix.FD_SETSIZE {
		return nil, errors.Join(errors.New("image viewer descriptor exceeds select capacity"), wake.Close(), stop.Close())
	}
	return &interactiveImageReader{input: input, wake: wake, stop: sync.OnceValue(stop.Close)}, nil
}

type interactiveImageReader struct {
	input *os.File
	wake  *os.File
	stop  func() error
}

func (r *interactiveImageReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	input, wake := int(r.input.Fd()), int(r.wake.Fd())
	if input < 0 || wake < 0 {
		return 0, os.ErrClosed
	}
	for {
		var ready unix.FdSet
		ready.Set(input)
		ready.Set(wake)
		_, err := unix.Select(max(input, wake)+1, &ready, nil, nil, nil)
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			return 0, err
		}
		if ready.IsSet(wake) {
			return 0, cancelreader.ErrCanceled
		}
		if ready.IsSet(input) {
			return r.input.Read(p)
		}
	}
}

// Closing the writer makes EOF readable for both current and future waits.
// Cancellation can race with key handling and cleanup. Never close stdin.
func (r *interactiveImageReader) Cancel() bool { return r.stop() == nil }

func (r *interactiveImageReader) Close() error {
	return errors.Join(r.stop(), r.wake.Close())
}
