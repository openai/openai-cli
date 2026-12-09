package images

import (
	"os"

	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// A copied command inherits the environment, but loses connection options supplied on the command line.
func imageConnectionOverride(root *cli.Command, name string) bool {
	if name == "profile" {
		return request.HasProfileSelection(root)
	}
	if root.Count(name) == 0 {
		return false
	}
	var env string
	switch name {
	case "base-url":
		env = "OPENAI_BASE_URL"
	case "api-key":
		env = "OPENAI_API_KEY"
	case "admin-api-key":
		env = "OPENAI_ADMIN_KEY"
	case "organization":
		env = "OPENAI_ORG_ID"
	case "project":
		env = "OPENAI_PROJECT_ID"
	case request.MTLSClientCertFileFlag:
		env = request.MTLSClientCertFileEnv
	case request.MTLSClientKeyFileFlag:
		env = request.MTLSClientKeyFileEnv
	default:
		return true
	}
	v, set := os.LookupEnv(env)
	return !set || root.String(name) != v
}
