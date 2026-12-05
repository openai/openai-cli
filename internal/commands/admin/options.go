// Package admin owns admin credential requirements and secure interactive setup.
package admin

import (
	"io"

	"github.com/openai/openai-go/v3/option"
	"github.com/urfave/cli/v3"
)

// Options supplies shared application policies to Admin workflows.
type Options struct {
	DefaultRequestOptions func(*cli.Command) []option.RequestOption
	TextOutput            func(*cli.Command) bool
	IsTerminal            func(io.Writer) bool
	DiagnosticsAllowed    func(*cli.Command) bool

	// Key creation uses the same request preparation and debug flags as the generated action.
	PrepareKeyCreate func(*cli.Command, io.Reader) ([]option.RequestOption, error)
	DebugRequested   func(*cli.Command) bool
}
