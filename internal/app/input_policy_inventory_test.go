package app_test

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	generated "github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
	"github.com/urfave/cli/v3"
)

// The generated tree is a process-global singleton. Capture its canonical
// actions before app assembly adds local commands and compatibility routes.
func TestGeneratedRequestInputPolicies(t *testing.T) {
	const worker = "OPENAI_TEST_REQUEST_INPUT_POLICIES"
	if os.Getenv(worker) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestGeneratedRequestInputPolicies$")
		cmd.Env = append(os.Environ(), worker+"=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	root := generated.Command
	routes := map[*cli.Command]string{}
	for _, group := range root.Commands {
		for _, action := range group.Commands {
			routes[action] = group.Name + " " + action.Name
		}
	}
	app.ConfigureCommand(root)
	// A partially annotated snapshot disables the fallback for the entire
	// tree. Both modes must still validate every request operand.
	for _, mode := range []string{"literal", "legacy"} {
		require.NoError(t, requestflag.ConfigureInputMode(root, mode))
	}

	// A newly generated any-valued flag needs an explicit review. Its Go
	// type alone cannot tell us whether text should stay literal.
	structured, other := map[string]string{}, map[string]string{}
	for action, route := range routes {
		companions := map[cli.Flag]bool{}
		for _, flag := range action.Flags {
			if alternative, ok := flag.(interface{ StructuredTarget() cli.Flag }); ok {
				companions[alternative.StructuredTarget()] = true
			}
		}
		var text, untyped []string
		for _, flag := range action.Flags {
			if companions[flag] {
				text = append(text, flag.Names()[0])
				continue
			}
			switch flag.(type) {
			case *requestflag.Flag[any], *requestflag.InnerFlag[any], *requestflag.Flag[[]any], *requestflag.InnerFlag[[]any]:
				untyped = append(untyped, flag.Names()[0])
			}
		}
		if len(text) > 0 {
			slices.Sort(text)
			structured[route] = strings.Join(text, " ")
		}
		if len(untyped) > 0 {
			slices.Sort(untyped)
			other[route] = strings.Join(untyped, " ")
		}
	}
	require.Equal(t, map[string]string{
		"audio:speech create":               "voice",
		"beta:responses compact":            "input instructions previous-response-id",
		"beta:responses create":             "conversation input instructions previous-response-id",
		"beta:responses:input-tokens count": "conversation input instructions previous-response-id",
		"chat:completions create":           "audio.voice prediction.content stop",
		"completions create":                "prompt stop",
		"decisions create":                  "input",
		"embeddings create":                 "input",
		"moderations create":                "input",
		"responses compact":                 "input instructions previous-response-id",
		"responses create":                  "conversation input instructions previous-response-id",
		"responses:input-tokens count":      "conversation input instructions previous-response-id",
		"vector-stores search":              "query",
	}, structured)
	require.Equal(t, map[string]string{
		"admin:organization:health:alert-rules create":          "filters.models filters.project-ids filters.service-tiers",
		"admin:organization:health:alert-rules update":          "filters.models filters.project-ids filters.service-tiers",
		"admin:organization:projects:health:alert-rules create": "filters.models filters.project-ids filters.service-tiers",
		"admin:organization:projects:health:alert-rules update": "filters.models filters.project-ids filters.service-tiers",
		"admin:organization:projects:roles update":              "permission",
		"admin:organization:roles update":                       "permission",
		"audio:transcriptions create":                           "chunking-strategy",
		"audio:voices create":                                   "model",
		"beta:responses create":                                 "context-management include tool-choice",
		"beta:responses:input-tokens count":                     "tool-choice",
		"chat:completions create":                               "function-call modality tool-choice",
		"fine-tuning:alpha:graders run":                         "item",
		"fine-tuning:jobs create":                               "hyperparameters.batch-size hyperparameters.learning-rate-multiplier hyperparameters.n-epochs integration",
		"realtime:calls accept":                                 "max-output-tokens tool-choice tracing truncation",
		"responses create":                                      "context-management include tool-choice",
		"responses:input-tokens count":                          "tool-choice",
	}, other)
}
