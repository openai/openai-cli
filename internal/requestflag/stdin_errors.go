package requestflag

import (
	"fmt"

	"github.com/urfave/cli/v3"
)

// StdinValueError identifies the declaration that rejected piped input.
// The diagnostic exposes only the declared name. Unwrap preserves the parsing cause.
type StdinValueError struct {
	name  string
	cause error
}

func (e *StdinValueError) Error() string {
	return fmt.Sprintf("cannot set flag %q from piped data", e.name)
}
func (e *StdinValueError) Unwrap() error    { return e.cause }
func (e *StdinValueError) FlagName() string { return e.name }

func stdinValueError(flag cli.Flag, cause error) error {
	return &StdinValueError{name: flag.Names()[0], cause: cause}
}
