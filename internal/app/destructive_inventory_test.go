package app_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	generated "github.com/openai/openai-cli/generated/commands"
	"github.com/openai/openai-cli/internal/app"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/stretchr/testify/require"
)

// Compare against the actual generated inventory after command retirement.
// Use a subprocess because the generated tree and its flags are mutable singletons.
func TestDestructiveInventoryCoversGeneratedCommands(t *testing.T) {
	const worker = "OPENAI_TEST_DESTRUCTIVE_INVENTORY"
	if os.Getenv(worker) != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDestructiveInventoryCoversGeneratedCommands$")
		cmd.Env = append(os.Environ(), worker+"=1")
		output, err := cmd.CombinedOutput()
		require.NoError(t, err, "%s", output)
		return
	}
	root := generated.Command
	commands.RemoveFineTuningCommands(root)
	subjects := app.DestructiveSubjectsForTest()
	for _, group := range root.Commands {
		for _, action := range group.Commands {
			switch action.Name {
			case "delete", "revoke", "archive", "cancel", "deactivate", "hangup", "reject", "rotate-secret", "pause", "remove":
			default:
				continue
			}
			route := group.Name + "/" + action.Name
			subject, ok := subjects[route]
			require.True(t, ok, "missing destructive action %s", route)
			var operands, pathFlags []string
			for _, word := range strings.Fields(subject) {
				if parameter, ok := strings.CutPrefix(word, "$"); ok && parameter != "certificate_ids" {
					operands = append(operands, parameter)
				}
			}
			for _, flag := range action.Flags {
				if field, ok := flag.(requestflag.InRequest); ok && field.GetPathParam() != "" {
					pathFlags = append(pathFlags, flag.Names()[0])
				}
			}
			require.ElementsMatch(t, pathFlags, operands, "%s must identify all its path operands", route)
			delete(subjects, route)
		}
	}
	require.Empty(t, subjects, "destructive actions no longer present in the generated tree")
}
