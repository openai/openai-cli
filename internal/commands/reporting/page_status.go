package reporting

import (
	"fmt"
	"net/http"

	"github.com/openai/openai-cli/internal/commands"
)

// CheckPageStatus runs after the SDK handles request errors. An accepted or
// partial response can contain valid JSON without providing a complete page.
func CheckPageStatus(source string, response *http.Response) error {
	if response != nil && response.StatusCode == http.StatusOK {
		return nil
	}
	detail := "did not return a response"
	if response != nil {
		detail = fmt.Sprintf("returned HTTP %d", response.StatusCode)
	}
	return &commands.LocalError{Message: fmt.Sprintf("The %s API %s. The CLI wrote no report. ", source, detail) +
		"Retry the same command. If this continues, check that your API endpoint returns HTTP 200 for each page."}
}
