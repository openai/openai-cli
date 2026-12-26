package admin

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/readable"
	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

var projectSetupFormats = []string{"auto", "text", "json", "jsonl", "pretty", "raw", "yaml"}

// Setup used to parse 01000 as 512 cents. Silently switching to decimal
// could raise an existing script's spending limit. Require an explicit choice.
type setupSpendLimitFlag struct {
	cli.Int64Flag
	implicitOctal bool
}

func (f *setupSpendLimitFlag) Set(name, value string) error {
	if err := f.Int64Flag.Set(name, value); err != nil {
		return err
	}
	digits := strings.TrimPrefix(value, "+")
	f.implicitOctal = len(digits) > 1 && digits[0] == '0' && !strings.ContainsRune("xXbBoO", rune(digits[1]))
	return nil
}

func (f *setupSpendLimitFlag) RunAction(ctx context.Context, cmd *cli.Command) error {
	// A single significant octal digit means the same amount in decimal.
	if f.implicitOctal && cmd.Int64(f.Name) >= 8 {
		return &SetupError{message: "Enter --monthly-spend-limit-cents without leading zeros. For octal, use the 0o prefix.", code: 3}
	}
	return f.Int64Flag.RunAction(ctx, cmd)
}

// RegisterProjectSetup adds the workflow before the admin and projects shortcuts are cloned.
func RegisterProjectSetup(root *cli.Command, policy Options) {
	projects := root.Command("admin:organization:projects")
	if projects == nil || projects.Command("setup") != nil {
		return
	}
	projects.Commands = append(projects.Commands, &cli.Command{
		Name: "setup", Usage: "Set up project access, spend limits, and permissions.",
		HideHelpCommand: true, DisableSliceFlagSeparator: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "name", Usage: "Name for the new project."},
			&cli.StringFlag{Name: "project-id", Usage: "Resume setup on this existing project instead of creating one."},
			&cli.StringFlag{Name: "residency", Usage: "Request a residency configuration when creating a project."},
			&cli.StringFlag{Name: "email", Usage: "Email of the teammate to add or invite."},
			&cli.BoolFlag{Name: "invite", Usage: "Invite an organization reader for a new project. On resume, check the invitation or membership."},
			&cli.BoolFlag{Name: "send-first-invite", Usage: "With --project-id and --invite, send the first invitation if setup previously stopped before sending it."},
			&cli.StringFlag{Name: "group-id", Usage: "Grant this organization group access to the project."},
			&cli.StringFlag{Name: "group-role-id", Usage: "Project role ID for the group. Scoped roles require the matching --project-id."},
			&cli.StringSliceFlag{Name: "rate-limit", Usage: "Set a model rate limit with MODEL:FIELD=VALUE. Repeat for each field or model."},
			&setupSpendLimitFlag{Int64Flag: cli.Int64Flag{Name: "monthly-spend-limit-cents", Usage: "Set the monthly hard spend limit in USD cents without leading zeros. For octal, use the 0o prefix.", OnlyOnce: true}},
			&cli.StringFlag{Name: "model-permission-mode", Usage: "Replace the model policy with allow_list or deny_list. Use with --model-id.", OnlyOnce: true},
			&cli.StringSliceFlag{Name: "model-id", Usage: "Model ID for the replacement policy. Repeat for each model."},
			&cli.StringSliceFlag{Name: "enable-tool", Usage: "Enable a hosted tool. Repeat for each tool."},
			&cli.StringSliceFlag{Name: "disable-tool", Usage: "Disable a hosted tool. Repeat for each tool."},
			&cli.BoolFlag{Name: "dry-run", Usage: "Preview the requested steps without contacting the API.", OnlyOnce: true},
			&cli.StringFlag{Name: "role", Value: "member", Usage: "Project role: member or owner."},
			&cli.BoolFlag{Name: "yes", Usage: "Apply the displayed setup steps without a confirmation prompt."},
		},
		Metadata: map[string]any{
			CredentialsRequiredMetadata:   true,
			"completion-root-flag-values": map[string][]string{"format": projectSetupFormats},
			"help-content": clihelp.Content{
				Description: "Use --email for an existing member. With --name, --invite sends an invitation. With --project-id, --invite checks for an invitation or membership. Add --send-first-invite only if the earlier setup stopped before sending. Use --group-id and --group-role-id to grant group access. Setup applies and verifies requested settings before granting access. " + setupRateLimitHelp + " Hosted tools include code_interpreter, file_search, image_generation, mcp, and web_search.",
				Notes:       "Preview with --dry-run. Scripts require --yes to apply. If an invitation may have been sent, omit --send-first-invite when resuming. The recipient must accept the invitation.",
				Examples: []clihelp.Example{
					{Description: "Preview project settings:", Command: "projects setup --name Demo --monthly-spend-limit-cents 2500 --model-permission-mode allow_list --model-id gpt-6-luna --disable-tool web_search --dry-run"},
					{Description: "Set up a project interactively:", Command: "projects setup"},
					{Description: "Create a project and verify a member in a script:", Command: "projects setup --name Demo --email alex@example.com --role member --yes --format json"},
				},
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error { return runProjectSetup(ctx, cmd, policy) },
	})
}

func runProjectSetup(ctx context.Context, cmd *cli.Command, policy Options) error {
	if cmd.Args().Present() {
		return &SetupError{message: "Use --name, --email, and --role instead of positional arguments.", code: 3}
	}
	root := cmd.Root()
	format := output.FormatOptions{Format: root.String("format"), Transform: root.String("transform"), RawOutput: root.Bool("raw-output"), Title: "Project setup"}
	mode := output.ResolveFormat(format)
	if !slices.Contains(projectSetupFormats, mode) {
		return &SetupError{message: "For project setup use --format text, json, jsonl, yaml, raw, or pretty.", code: 3}
	}

	stdin, ok := root.Reader.(*os.File)
	interactive := ok && os.Getenv("CI") == "" && mode == "text" && policy.TextOutput(root) && root.String("transform-error") == "" &&
		policy.IsTerminal(stdin) && policy.IsTerminal(os.Stderr) && policy.IsTerminal(root.Writer)
	if !interactive && !cmd.Bool("yes") && !cmd.Bool("dry-run") {
		return &SetupError{message: "Preview with --dry-run or supply --yes to apply project setup.", code: 3}
	}
	name, email, role := cmd.String("name"), cmd.String("email"), cmd.String("role")
	settings, err := parseProjectSetupSettings(cmd)
	if err != nil {
		return err
	}
	reader := bufio.NewReader(root.Reader)
	if interactive && !cmd.IsSet("name") && !cmd.IsSet("project-id") {
		name, err = projectSetupPrompt(reader, os.Stderr, "Project name: ")
		if err != nil {
			return err
		}
	}
	if interactive && !cmd.IsSet("email") && !cmd.IsSet("group-id") && settings == nil {
		email, err = projectSetupPrompt(reader, os.Stderr, "Teammate email: ")
		if err != nil {
			return err
		}
	}
	if interactive && email != "" && !cmd.IsSet("role") && !cmd.Bool("yes") && !cmd.Bool("dry-run") {
		answer, err := projectSetupPrompt(reader, os.Stderr, "Role (member or owner) [member]: ")
		if err != nil {
			return err
		}
		if answer != "" {
			role = answer
		}
	}
	input := projectSetupInput{
		Settings: settings, Name: name, ProjectID: cmd.String("project-id"), Residency: cmd.String("residency"),
		Email: email, Role: role, Invite: cmd.Bool("invite"), SendFirstInvite: cmd.Bool("send-first-invite"),
		GroupID: cmd.String("group-id"), GroupRoleID: cmd.String("group-role-id"),
	}
	if err := input.validate(cmd); err != nil {
		return err
	}
	org, err := projectSetupOrganization(cmd)
	if err != nil {
		return err
	}
	if org != "" && (!projectSetupID(cmd, org) || strings.HasPrefix(strings.ToLower(org), "sk-")) {
		return &SetupError{message: "Check the organization ID.", code: 3}
	}
	preview := input.preview(org)
	if cmd.Bool("dry-run") {
		return writeProjectSetupReceipt(cmd, policy, format, mode, preview, struct {
			DryRun bool     `json:"dry_run"`
			Steps  []string `json:"steps"`
		}{true, strings.Split(preview, "\n")})
	}
	if err := CheckCredentials(cmd); err != nil {
		return err
	}
	if !cmd.Bool("yes") {
		prompt := preview + "\nApply these changes? [y/N] "
		answer, err := projectSetupPrompt(reader, os.Stderr, prompt)
		if err != nil {
			return err
		}
		if !strings.EqualFold(answer, "y") && !strings.EqualFold(answer, "yes") {
			_, err := fmt.Fprintln(os.Stderr, "Canceled. No project was created.")
			return err
		}
	}
	ctx, stop := adminSetupSignalContext(ctx)
	defer stop()
	result, err := executeProjectSetup(ctx, cmd, policy, input)
	if err != nil {
		return err
	}
	if err := writeProjectSetupReceipt(cmd, policy, format, mode, result.summary(), result); err != nil {
		return &SetupError{message: "Project setup finished, but the receipt could not be written. Check project " + result.ProjectID + " before retrying."}
	}
	return nil
}

func projectSetupOrganization(cmd *cli.Command) (string, error) {
	if selection, ok := requestconfig.ConfiguredProjectContext(cmd.Root()); ok {
		return selection.Organization.Value, nil
	}
	const header = "OpenAI-Organization"
	headers, err := requestconfig.Headers(cmd)
	if err != nil {
		return "", err
	}
	// Request headers override the CLI organization option, even when explicitly empty.
	if values, ok := headers[http.CanonicalHeaderKey(header)]; ok {
		return values[0], nil
	}
	if cmd.IsSet("organization") {
		return cmd.String("organization"), nil
	}
	// The SDK applies its custom headers after environment credentials and organization defaults.
	org := os.Getenv("OPENAI_ORG_ID")
	for line := range strings.SplitSeq(os.Getenv("OPENAI_CUSTOM_HEADERS"), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if ok && strings.EqualFold(strings.TrimSpace(name), header) {
			org = strings.TrimSpace(value)
		}
	}
	return org, nil
}

type projectSetupInput struct {
	Settings                   *projectSetupSettings
	Name, ProjectID, Residency string
	Email, Role                string
	Invite, SendFirstInvite    bool
	GroupID, GroupRoleID       string
}

func (in projectSetupInput) validate(cmd *cli.Command) error {
	invalid := func(message string) error { return &SetupError{message: message, code: 3} }
	if (in.ProjectID == "") == (in.Name == "") || (cmd.IsSet("project-id") && in.ProjectID == "") || (cmd.IsSet("name") && in.Name == "") {
		return invalid("Supply one of --name for creation or --project-id to resume.")
	}
	if in.Name != "" && !projectSetupField(in.Name) {
		return invalid("Enter a project name on a single line.")
	}
	if in.Residency != "" && (in.ProjectID != "" || !projectSetupField(in.Residency)) {
		return invalid("Use --residency only when creating a project.")
	}
	if in.SendFirstInvite && (in.ProjectID == "" || !in.Invite) {
		return invalid("--send-first-invite requires --project-id and --invite.")
	}
	if in.Email == "" && in.GroupID == "" && in.Settings == nil {
		return invalid("Supply --email for a teammate or --group-id and --group-role-id for a group.")
	}
	if (in.GroupID == "") != (in.GroupRoleID == "") {
		return invalid("Supply --group-id and --group-role-id together.")
	}
	if in.Email != "" {
		if err := validateProjectInvite(in.Email, in.Role); err != nil {
			return err
		}
	} else if in.Invite || cmd.IsSet("role") {
		return invalid("--role and --invite require --email.")
	}
	for _, id := range []string{in.ProjectID, in.GroupID} {
		if id != "" && !projectSetupID(cmd, id) {
			return invalid("Check the project, group, and role IDs.")
		}
	}
	if in.GroupRoleID != "" && !projectSetupRoleID(cmd, in.ProjectID, in.GroupRoleID) {
		return invalid("Check --group-role-id. A scoped role requires the matching --project-id.")
	}
	for _, value := range []string{in.Name, in.Email, in.Residency} {
		if containsAdminCredential(cmd, value) {
			return invalid("A project setup value contains a credential.")
		}
	}
	return nil
}

var hexResourceID = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)

// Custom roles use role_<project ID>~<32 hexadecimal digits>. Permit that
// delimiter only for an exact project match. Keep other IDs unchanged.
func projectSetupRoleID(cmd *cli.Command, project, id string) bool {
	if scope, suffix, custom := strings.Cut(id, "~"); custom {
		return strings.HasPrefix(project, "proj_") && len(project) > len("proj_") &&
			projectSetupID(cmd, project) && scope == "role_"+project && hexResourceID.MatchString(suffix) &&
			!containsConfiguredAdminCredential(id, requestconfig.ConfiguredCredentials(cmd.Root(), os.LookupEnv))
	}
	if _, scope, scoped := strings.Cut(id, "__api-project__"); scoped && (project == "" || scope != project) {
		return false
	}
	return projectSetupID(cmd, id)
}

func validateProjectInvite(email, role string) error {
	address, err := mail.ParseAddress(email)
	if !projectSetupField(email) || err != nil || address.Address != email {
		return &SetupError{message: "Enter the teammate's email address.", code: 3}
	}
	if role != "member" && role != "owner" {
		return &SetupError{message: "Choose --role member or --role owner.", code: 3}
	}
	return nil
}

func (in projectSetupInput) preview(org string) string {
	if org == "" {
		org = "selected by the Admin credential"
	}
	lines := []string{"Organization: " + org}
	if in.ProjectID == "" {
		lines = append(lines, "Create project: "+in.Name)
	} else {
		lines = append(lines, "Resume project: "+in.ProjectID)
	}
	if in.Residency != "" {
		lines = append(lines, "Requested residency: "+in.Residency)
	}
	lines = append(lines, in.Settings.lines()...)
	if in.Email != "" {
		action := "Add existing organization member"
		switch {
		case in.SendFirstInvite:
			action = "Send first invitation as organization reader if no invitation or membership exists"
		case in.Invite && in.ProjectID != "":
			action = "Check existing invitation or membership"
		case in.Invite:
			action = "Invite as organization reader"
		}
		lines = append(lines, fmt.Sprintf("%s: %s (project %s)", action, in.Email, in.Role))
	}
	if in.GroupID != "" {
		lines = append(lines, fmt.Sprintf("Grant group %s project role %s", in.GroupID, in.GroupRoleID))
	}
	return strings.Join(lines, "\n")
}

func writeProjectSetupReceipt(cmd *cli.Command, policy Options, format output.FormatOptions, mode, text string, result any) error {
	root := cmd.Root()
	if mode == "text" && format.Transform == "" && !format.RawOutput {
		return readable.WriteText(root.Writer, text)
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	data, err = output.FormatJSON(gjson.ParseBytes(data), format, root.Writer, policy.IsTerminal(root.Writer))
	if err != nil {
		return err
	}
	n, err := root.Writer.Write(data)
	if err == nil && n != len(data) {
		return io.ErrShortWrite
	}
	return err
}

func projectSetupPrompt(reader *bufio.Reader, out io.Writer, prompt string) (string, error) {
	return readAdminPrompt(reader, out, prompt, "No project was created.")
}

func readAdminPrompt(reader *bufio.Reader, out io.Writer, prompt, outcome string) (string, error) {
	if _, err := io.WriteString(out, prompt); err != nil {
		return "", &SetupError{message: "Could not display the prompt. " + outcome}
	}
	answer, err := reader.ReadString('\n')
	if err != nil {
		return "", &SetupError{message: "Input ended before confirmation. " + outcome, code: 3}
	}
	return strings.TrimSpace(answer), nil
}

func projectSetupField(value string) bool {
	return strings.TrimSpace(value) != "" && utf8.ValidString(value) &&
		strings.IndexFunc(value, unicode.IsControl) == -1 && readable.EscapeDirectionalControls(value) == value
}
