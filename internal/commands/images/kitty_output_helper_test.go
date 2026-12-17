package images

import (
	"os"
	"testing"

	"github.com/openai/openai-cli/internal/terminalimage"
)

// The terminal writer re-executes the current binary. Dispatch it before
// testing parses arguments, or every writer starts the image suite again.
func TestMain(m *testing.M) {
	if handled, err := terminalimage.RunKittyOutputHelper(os.Args); handled {
		if err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}
