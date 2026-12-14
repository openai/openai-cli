package reporting

import (
	"fmt"
	"net/http"

	"github.com/openai/openai-cli/internal/commands"
)

// CheckPageStatus runs after the SDK handles request errors. An accepted or
// partial response can contain valid JSON without providing a complete page.
func CheckPageStatus(source string, response *http.Response) error {
	if response == nil {
		return &commands.LocalError{Message: "Missing report response. No report was written."}
	}
	if response.StatusCode != http.StatusOK {
		return &commands.LocalError{Message: fmt.Sprintf("The %s API returned HTTP %d. A complete page requires HTTP 200. No report was written.", source, response.StatusCode)}
	}
	return nil
}
