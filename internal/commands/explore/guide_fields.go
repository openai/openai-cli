package explore

import (
	"regexp"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/autocomplete"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/readable"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/urfave/cli/v3"
)

type guideField struct {
	name, help                           string
	required, boolean, repeatable        bool
	choices                              []string
	positional, fromRequest, requestFile bool
	structuredFor                        string
}

var guideFlagName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]*$`)

// Only a single, unambiguous operand can be represented as one field.
// A positional file with a named equivalent uses the named flag instead.
var singleOperand = regexp.MustCompile(`^[A-Z][A-Z0-9_-]*(\|[a-z]+)?$`)

func guideOperand(command *cli.Command) (string, bool) {
	if file, _ := command.Metadata["completion-positional-file"].(string); file != "" {
		return "", true
	}
	usage := command.ArgsUsage
	if usage == "" && len(command.Arguments) == 0 {
		return "", true
	}
	return usage, singleOperand.MatchString(usage) && len(command.Arguments) <= 1
}

func (f guideField) label() string {
	if f.positional {
		return f.name
	}
	return "--" + f.name
}

// Use only local declarations. The caller handles connection options separately.
// An unopened request flag reports IsSet for constants supplied by the generator.
func guideInput(flag cli.Flag) bool {
	names := flag.Names()
	if len(names) == 0 || !guideFlagName.MatchString(names[0]) {
		return false
	}
	if req, ok := flag.(requestflag.InRequest); ok && (flag.IsSet() || req.GetHeaderPath() != "") {
		return false
	}
	for _, name := range names {
		switch strings.ToLower(name) {
		case "help", "api-key", "admin-api-key", "webhook-secret", "header", "authorization", "password",
			"secret", "token", "access-token", "private-key", "profile", "base-url",
			requestconfig.MTLSClientCertFileFlag, requestconfig.MTLSClientKeyFileFlag:
			return false
		}
	}
	return true
}

// Defer resolving help and choices until the user opens this command.
func guideHasFields(command *cli.Command) bool {
	operand, supported := guideOperand(command)
	return supported && (operand != "" || slices.ContainsFunc(command.VisibleFlags(), guideInput))
}

// Keep declaration order within each group. Never read live defaults or apply
// flags to the command that the real parser will later execute.
func guideFields(root, command *cli.Command) []guideField {
	var required, optional []guideField
	operand, supported := guideOperand(command)
	if !supported {
		return nil
	}
	if operand != "" {
		required = append(required, guideField{name: operand, required: true, positional: true, help: readable.InlineText(command.Usage)})
	}
	file, _ := command.Metadata["completion-positional-file"].(string)
	requestFile := requestconfig.RequestFileFlag(command)
	for _, flag := range command.VisibleFlags() {
		if !guideInput(flag) {
			continue
		}
		field := guideField{name: flag.Names()[0]}
		help, _, _ := strings.Cut(strings.TrimSpace(clihelp.SearchFlagText(command, flag)), "\n")
		field.help = readable.InlineText(help)
		switch f := flag.(type) {
		case requestflag.RequiredFlagOrStdin:
			field.required = f.IsRequiredAsFlagOrStdin()
		case cli.RequiredFlag:
			field.required = f.IsRequired()
		}
		if file == field.name {
			field.required = true
		}
		if requestFile != nil {
			field.requestFile = flag == requestFile
			_, field.fromRequest = flag.(requestflag.RequiredFlagOrStdin)
		}
		if companion, ok := flag.(interface{ StructuredTargetName() string }); ok {
			field.structuredFor = companion.StructuredTargetName()
		}
		if doc, ok := flag.(cli.DocGenerationFlag); ok {
			field.boolean = !doc.TakesValue()
		}
		if multi, ok := flag.(cli.DocGenerationMultiValueFlag); ok {
			field.repeatable = multi.IsMultiValueFlag()
		}
		for _, value := range autocomplete.StaticFlagChoices(root, flag) {
			if value != "" && readable.InlineText(value) == value {
				field.choices = append(field.choices, value)
			}
		}
		if field.boolean && len(field.choices) == 0 {
			field.choices = []string{"true", "false"}
		}
		if field.required {
			required = append(required, field)
		} else {
			optional = append(optional, field)
		}
	}
	return append(required, optional...)
}
