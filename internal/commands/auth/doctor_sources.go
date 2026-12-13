package auth

import (
	"strings"

	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// Only fixed source labels cross the reporting boundary. Even profile names
// and the host of a custom endpoint can contain private values.
type doctorSource struct {
	Source    string   `json:"source"`
	Empty     bool     `json:"empty,omitempty"`
	Overrides []string `json:"overrides,omitempty"`
}

type doctorSources struct {
	Profile      doctorSource `json:"profile"`
	BaseURL      doctorSource `json:"base_url"`
	API          doctorSource `json:"api_credential"`
	Organization doctorSource `json:"organization"`
	Project      doctorSource `json:"project"`
}

func sourceLabel(source string) string {
	return strings.TrimPrefix(strings.TrimPrefix(source, "environment:"), "flag:")
}

func (config authConfiguration) doctorSources(root *cli.Command) doctorSources {
	// Take the winner from auth status. List other inputs only when present.
	source := func(winner string, empty bool, flag, variable, header string, saved bool) doctorSource {
		if strings.HasPrefix(winner, "profile:") {
			winner = "profile"
		}
		result := doctorSource{Source: winner, Empty: empty && winner != "unset"}
		add := func(name string, present bool) {
			if present && name != winner {
				result.Overrides = append(result.Overrides, name)
			}
		}
		add("flag:--"+flag, request.ExplicitRootFlag(root, flag))
		_, present := config.environment[variable]
		add("environment:"+variable, present)
		add("profile", saved)
		add("environment:OPENAI_CUSTOM_HEADERS", header != "" && config.inherited.Values(header) != nil)
		return result
	}
	org, project := config.selection.Organization, config.selection.Project
	return doctorSources{
		Profile:      source(config.profile.Source, config.profile.Value == "", "profile", "OPENAI_PROFILE", "", false),
		BaseURL:      source(config.baseSource, false, "base-url", "OPENAI_BASE_URL", "", false),
		API:          source(config.api.Source, !config.api.Configured, "api-key", "OPENAI_API_KEY", "Authorization", false),
		Organization: source(org.Source, org.Value == "", "organization", "OPENAI_ORG_ID", "OpenAI-Organization", config.saved.Organization != nil),
		Project:      source(project.Source, project.Value == "", "project", "OPENAI_PROJECT_ID", "OpenAI-Project", config.saved.Project != nil),
	}
}
