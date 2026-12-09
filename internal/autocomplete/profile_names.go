package autocomplete

import (
	"context"
	"os"
	"regexp"
	"slices"

	"github.com/openai/openai-cli/internal/profiles"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// Shell adapters can insert a suggestion without quoting it.
var shellProfileName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

func profileNameCompletion(root *cli.Command, used []cli.Flag, prefix, assignment string, style CompletionStyle) CompletionResult {
	none := CompletionResult{Behavior: ShellCompletionBehaviorNoComplete}
	// Completion parses names only. It cannot redact arbitrary command-line credentials.
	for _, flag := range used {
		switch flag.Names()[0] {
		case "api-key", "admin-api-key", "webhook-secret", "header", "base-url":
			return none
		}
	}
	path, err := profiles.Path()
	if err != nil {
		return none
	}
	registry, err := profiles.Load(context.Background(), path)
	if err != nil {
		return none
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	var names []string
	for name, profile := range registry.Profiles {
		if profile.BaseURL == nil && shellProfileName.MatchString(name) && !request.ContainsCredential(name, secrets) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return matchingValues(NewValueCompletions(names), prefix, assignment, style)
}
