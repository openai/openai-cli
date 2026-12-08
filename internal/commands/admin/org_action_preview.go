package admin

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/apiquery"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-cli/internal/terminal"
	"github.com/urfave/cli/v3"
)

const orgActionHelp = "Use --dry-run for an offline preview. Use --yes to skip confirmation in a text terminal. Pipes, CI, and machine output apply without prompting."

func orgDryRunFlag() *cli.BoolFlag {
	return &cli.BoolFlag{Name: "dry-run", Usage: "Preview the requested change without API requests.", OnlyOnce: true, Local: true}
}

func orgActionFlags() []cli.Flag {
	return []cli.Flag{
		orgDryRunFlag(),
		&cli.BoolFlag{Name: "yes", Usage: "Apply without an interactive prompt.", OnlyOnce: true, Local: true},
	}
}

func orgActionExamples(description, command string) []clihelp.Example {
	return []clihelp.Example{
		{Description: "Preview without API requests:", Command: command + " --dry-run"},
		{Description: description, Command: command},
	}
}

// Keep existing noninteractive invocations working. The combined bootstrap
// workflow retains its stricter requirement for explicit script approval.
func confirmOrgAction(cmd *cli.Command, policy Options) bool {
	root := cmd.Root()
	stdin, ok := root.Reader.(*os.File)
	return !cmd.Bool("dry-run") && !cmd.Bool("yes") && ok && !terminal.InCI(os.Getenv) &&
		root.String("transform") == "" && !root.Bool("raw-output") && policy.TextOutput(root) &&
		root.String("transform-error") == "" && policy.IsTerminal(stdin) && policy.IsTerminal(os.Stderr) && policy.IsTerminal(root.Writer)
}

// Preview uses the same request parser and operand normalization as apply.
// Discard options here. No client or transport participates in this path.
func previewOrgProject(cmd *cli.Command, policy Options) error {
	var plan orgActionPlan
	_, err := requestconfig.FlagOptions(cmd, apiquery.NestedQueryFormatBrackets, apiquery.ArrayQueryFormatBrackets,
		requestconfig.ApplicationJSON, false, os.Stdin, requestconfig.PreparationHooks{
			PrepareResolvedInputs: func(contents requestflag.RequestContents) error {
				var err error
				plan, err = normalizeOrgProject(cmd, contents.Body)
				return err
			},
		})
	if err != nil {
		return err
	}
	return plan.present(cmd, policy)
}

type orgActionPlan struct {
	DryRun           bool   `json:"dry_run"`
	Action           string `json:"action"`
	Organization     string `json:"organization_id,omitempty"`
	Project          string `json:"project"`
	UserID           string `json:"user_id,omitempty"`
	Residency        string `json:"residency,omitempty"`
	ExternalKeyID    string `json:"external_key_id,omitempty"`
	AdditionalFields int    `json:"additional_fields,omitempty"`
	Email            string `json:"email,omitempty"`
	OrganizationRole string `json:"organization_role,omitempty"`
	Group            string `json:"group,omitempty"`
	Role             string `json:"role,omitempty"`
}

func projectActionPlan(name string, body map[string]any) orgActionPlan {
	plan := orgActionPlan{Action: "create", Project: name}
	for field, value := range body {
		if field == "name" {
			continue
		}
		// Optional CLI flags use pointers. Piped JSON supplies plain strings.
		if ptr, ok := value.(*string); ok && ptr != nil {
			value = *ptr
		}
		text, ok := value.(string)
		switch {
		case field == "residency" && ok && text != "":
			plan.Residency = text
		case field == "external_key_id" && ok && text != "":
			plan.ExternalKeyID = text
		default:
			// Never echo arbitrary request fields or values to the terminal.
			plan.AdditionalFields++
		}
	}
	return plan
}

var errOrgActionCanceled = errors.New("canceled organization action")

func (p orgActionPlan) present(cmd *cli.Command, policy Options) error {
	p.DryRun = cmd.Bool("dry-run")
	if p.DryRun && cmd.Bool("yes") {
		return &SetupError{message: "Choose --dry-run to preview or --yes to apply.", code: 3}
	}
	org, err := projectSetupOrganization(cmd)
	if err != nil {
		return err
	}
	if org != "" && (!projectSetupID(cmd, org) || strings.HasPrefix(strings.ToLower(org), "sk-")) {
		return &SetupError{message: "Check the organization ID.", code: 3}
	}
	p.Organization = org
	root := cmd.Root()
	secrets := requestconfig.ConfiguredCredentials(root, os.LookupEnv)
	for _, value := range []string{p.Organization, p.Project, p.UserID, p.Residency, p.ExternalKeyID, p.Email, p.Group, p.Role} {
		if value != "" && (!projectSetupField(value) || containsConfiguredAdminCredential(value, secrets)) {
			return &SetupError{message: "Check the target and request fields before continuing.", code: 3}
		}
	}
	if p.DryRun {
		format := output.FormatOptions{Format: root.String("format"), Transform: root.String("transform"), RawOutput: root.Bool("raw-output"), Title: "Preview"}
		mode := output.ResolveFormat(format)
		if !slices.Contains(projectSetupFormats, mode) {
			return &SetupError{message: "Use --format text, json, jsonl, yaml, raw, or pretty for previews.", code: 3}
		}
		return writeProjectSetupReceipt(cmd, policy, format, mode, "Preview only. No API requests.\n"+p.summary(), p)
	}
	answer, err := readAdminPrompt(bufio.NewReader(root.Reader), os.Stderr, p.summary()+"\nApply this change? [y/N] ", "No changes were sent.")
	if err != nil {
		return err
	}
	if strings.EqualFold(answer, "y") || strings.EqualFold(answer, "yes") {
		return nil
	}
	if _, err := fmt.Fprintln(os.Stderr, "Canceled. No changes were sent."); err != nil {
		return err
	}
	return errOrgActionCanceled
}

func orgActionTarget(requested, id string) string {
	if requested == id {
		return id
	}
	return requested + " (" + id + ")"
}

func (p orgActionPlan) summary() string {
	org := p.Organization
	if org == "" {
		org = "selected by the Admin credential"
	}
	lines := []string{"Organization: " + org}
	switch p.Action {
	case "archive":
		lines = append(lines, "Archive project: "+p.Project, "Archived projects cannot be used or updated. The API cannot undo this change.")
	case "remove_member":
		lines = append(lines, "Project: "+p.Project, "Remove member: "+p.UserID, "The user stays in the organization and may retain access through groups.")
	case "create":
		lines = append(lines, "Create project: "+p.Project)
		if p.Residency != "" {
			lines = append(lines, "Residency: "+p.Residency)
		}
		if p.ExternalKeyID != "" {
			lines = append(lines, "External key ID: "+p.ExternalKeyID)
		}
		if p.AdditionalFields > 0 {
			lines = append(lines, fmt.Sprintf("Additional request fields not shown: %d", p.AdditionalFields))
		}
	case "invite":
		lines = append(lines, "Project: "+p.Project, "Invite: "+p.Email, "Organization role: "+p.OrganizationRole, "Project role: "+p.Role, "The CLI checks existing access and pending invitations before sending.")
	case "grant":
		lines = append(lines, "Project: "+p.Project, "Group: "+p.Group, "Grant project role: "+p.Role, "The CLI checks existing access before granting the role.")
	}
	return strings.Join(lines, "\n")
}
