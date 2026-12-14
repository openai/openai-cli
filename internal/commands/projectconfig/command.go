package projectconfig

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

func Register(root *cli.Command, defaults policy) {
	admin := root.Command("admin")
	if admin == nil || admin.Command("config") != nil {
		return
	}
	group := &cli.Command{Name: "config", Usage: "Validate, preview and apply configuration for one workspace.", HideHelpCommand: true}
	flag := func(name, usage string) cli.Flag { return &cli.StringFlag{Name: name, Usage: usage, OnlyOnce: true} }
	toggle := func(name, usage string) cli.Flag { return &cli.BoolFlag{Name: name, Usage: usage, OnlyOnce: true} }
	file := func() cli.Flag { return flag("file", "Read a local version 1 configuration file.") }
	add := func(name, usage, example string, flags ...cli.Flag) {
		group.Commands = append(group.Commands, &cli.Command{Name: name, Usage: usage, Flags: flags, HideHelpCommand: true,
			Metadata: map[string]any{
				"completion-root-flag-values": map[string][]string{"format": {"text", "json"}},
				"help-content": clihelp.Content{Description: usage + " Use --format json for structured output. Keep plans and state private. Partial changes do not roll back automatically.",
					Examples: []clihelp.Example{{Description: usage, Command: "admin config " + name + " " + example}}},
			},
			Action: func(ctx context.Context, cmd *cli.Command) error {
				if err := execute(ctx, cmd, defaults); err != nil {
					return &commands.LocalError{Message: err.Error()}
				}
				return nil
			}})
	}
	add("validate", "Check local configuration, references and pinned skill files offline.", "--file organization.yaml", file())
	add("bundle", "Fetch a GitHub skill at an immutable commit for offline use.",
		"--repo example/skills --revision 0123456789012345678901234567890123456789 --path skills/search --out search.bundle.json",
		flag("repo", "GitHub owner/repository."),
		flag("revision", "Full lowercase Git commit SHA."),
		flag("path", "Skill directory in the repository."),
		flag("out", "Create a new private bundle file."),
		toggle("private", "Use GH_TOKEN for this GitHub request."))
	add("plan", "Preview changes using read-only requests. Blocked previews exit nonzero.",
		"--file organization.yaml --out organization.plan.json", file(),
		flag("out", "Save a new plan for exact approval."),
		toggle("force", "Review changes despite detected remote drift."),
		toggle("upgrade", "Review a changed skill origin or bundle revision."),
		toggle("prune", "Review removal of owned resources missing from the source."),
		toggle("archive-projects", "With --prune, allow permanent project archival."),
		toggle("allow-credential-loss", "With --prune, allow deletion of vaults and their credentials."))
	add("apply", "Apply one approved plan. Resume the same plan after a partial run.",
		"--plan organization.plan.json --confirm PLAN_SHA256",
		flag("plan", "Read a saved plan."),
		flag("resume", "Resume this saved plan from private workspace state."),
		flag("confirm", "Exact approval SHA-256 printed by plan."),
		flag("resolve", "Only with --resume after independent inspection. Supply a verified ID, skill ID@version, removed, or no-write."))
	admin.Commands = append(admin.Commands, group)
}

func execute(ctx context.Context, cmd *cli.Command, defaults policy) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	var storage *store
	root := cmd.Root()
	if cmd.Args().Present() {
		return errors.New("Use named config flags only.")
	}
	for _, key := range []string{"debug", "debug-body", "debug-sse", "debug-event-timing", "debug-max-bytes", "debug-max-events", "transform", "raw-output", "request-file", "header"} {
		if root.IsSet(key) || cmd.IsSet(key) {
			return errors.New("Configuration commands do not accept custom headers, debug capture, transformations or request files.")
		}
	}
	if os.Getenv("OPENAI_CUSTOM_HEADERS") != "" {
		return errors.New("Clear OPENAI_CUSTOM_HEADERS before using configuration commands.")
	}
	if !slices.Contains([]string{"", "auto", "json", "text"}, root.String("format")) {
		return errors.New("Use --format text or json.")
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	secrets = append(secrets, os.Getenv("GH_TOKEN"))
	style := listview.ReportStyle(root.Writer)
	emit := func(value any, text string) error {
		// Neither the workspace lock nor the SIGINT handler belongs to a blocked sink.
		cancelled := ctx.Err()
		if storage != nil {
			storage.close()
		}
		stop()
		w := output.Writer{Context: context.WithoutCancel(ctx), Sink: root.Writer}
		if root.String("format") == "json" {
			text = string(encoded(value))
		}
		if _, err := w.WriteString(text); err != nil {
			return errors.New("Could not write the configuration report. Check the output destination.")
		}
		return cancelled
	}
	if cmd.Name == "bundle" {
		b := bundle{Repository: cmd.String("repo"), Revision: cmd.String("revision"), Directory: cmd.String("path")}
		key := ""
		if cmd.Bool("private") {
			key = os.Getenv("GH_TOKEN")
			if key == "" || request.ContainsCredential(key, secrets[:len(secrets)-1]) {
				return errors.New("Set a separate GH_TOKEN for access to the private repository.")
			}
		}
		if cmd.String("out") == "" {
			return errOutput
		}
		if err := b.fetch(githubReader(ctx, b.Repository, key), secrets); err != nil {
			return err
		}
		data := encoded(b)
		if err := writeNew(cmd.String("out"), data); err != nil {
			return err
		}
		return emit(object{"status": "saved", "sha256": hash(data), "revision": b.Revision}, style.Label("Bundle SHA-256")+"\n  "+hash(data)+"\n")
	}

	file := cmd.String("file")
	var p plan
	resume := cmd.IsSet("resume")
	if cmd.Name == "apply" {
		if cmd.IsSet("plan") == resume || cmd.IsSet("resolve") && !resume {
			return errors.New("Use exactly one of --plan or --resume. Only --resume accepts --resolve.")
		}
		name := cmd.String("plan")
		if resume {
			name = cmd.String("resume")
		}
		rootDir, err := os.OpenRoot(filepath.Dir(name))
		if err != nil {
			return errApproval
		}
		defer rootDir.Close()
		data, err := (sources{root: rootDir, secrets: secrets}).selected(filepath.Base(name))
		if err != nil || canonical(data, &p) != nil || p.Approval == "" || p.Approval != cmd.String("confirm") || p.Approval != p.checksum() || p.Status != "ready" || !filepath.IsAbs(p.Target.Source) {
			return errApproval
		}
		file = p.Target.Source
	}
	m, err := loadManifest(file, secrets)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if cmd.Name == "validate" {
		message := fmt.Sprintf("%s  ·  %s\n  %s  %s\n", style.Label("Valid configuration"), m.Workspace, style.Note("Resource order"), strings.Join(m.order, ", "))
		return emit(object{"status": "valid", "workspace": m.Workspace, "order": m.order, "inputs_sha256": m.fingerprint}, message)
	}
	a, err := newAPI(cmd, m, defaults, secrets)
	if err != nil {
		return err
	}
	if cmd.Name == "apply" && (p.Target != a.target || p.Inputs != m.fingerprint) {
		return errStale
	}
	storage, st, err := openStore(a.target)
	if err != nil {
		return err
	}
	defer storage.close()
	if st.Pending != nil && (!localPath(st.Pending.Key) || secret([]byte(st.Pending.Key), secrets) || st.Pending.ID != "" && !a.validID(st.Pending.ID) || st.Pending.Version != "" && !a.validVersion(st.Pending.Version)) {
		return errState
	}
	if cmd.Name == "plan" {
		opts := options{cmd.Bool("force"), cmd.Bool("upgrade"), cmd.Bool("prune"), cmd.Bool("archive-projects"), cmd.Bool("allow-credential-loss")}
		if !opts.Prune && (opts.Archive || opts.CredentialLoss) {
			return errors.New("Project archival and credential loss require --prune.")
		}
		p, err = buildPlan(ctx, m, a, st, opts)
		if err != nil {
			return err
		}
		if cmd.IsSet("out") {
			if err := writeNew(cmd.String("out"), encoded(p)); err != nil {
				return err
			}
		}
		if err := emit(p, preview(p, style)); err != nil {
			return err
		}
		if p.Status != "ready" {
			return errors.New("Plan blocked. Resolve all reported conflicts before applying.")
		}
		return nil
	}
	durable := st.Next
	if st.Plan != p.Approval {
		durable = 0
	}
	save := func(next *state) error {
		if err := storage.save(next); err != nil {
			return err
		}
		durable = next.Next
		return nil
	}
	x := run{api: a, source: m, plan: p, state: &st, save: save}
	err = x.apply(ctx, cmd.String("confirm"), resume, cmd.String("resolve"))
	status, title := "applied", style.Label("Plan applied")
	if err != nil {
		status, title = "stopped", style.Warning("Plan stopped")
	}
	completed := durable
	out := object{"status": status, "completed": completed, "total": len(p.Operations), "pending": st.Pending, "approval_sha256": p.Approval}
	operations := "operations"
	if len(p.Operations) == 1 {
		operations = "operation"
	}
	message := fmt.Sprintf("%s  ·  %d of %d %s complete\n", title, completed, len(p.Operations), operations)
	if st.Pending != nil {
		message += "  " + style.Warning("Pending verification") + "  " + st.Pending.Key + "  " + st.Pending.ID + "\n"
	}
	return errors.Join(err, emit(out, message))
}

func preview(p plan, style listview.Style) string {
	var b strings.Builder
	title := style.Label("Plan ready")
	if p.Status != "ready" {
		title = style.Warning("Plan blocked")
	}
	fmt.Fprintf(&b, "%s  ·  %s\n", title, p.Target.Workspace)
	target := func(label, value string) {
		fmt.Fprintf(&b, "  %s  %s\n", style.Note(fmt.Sprintf("%-12s", label)), value)
	}
	target("Organization", p.Target.Organization)
	if p.Target.Project != "" {
		target("Project", p.Target.Project)
	}
	target("Endpoint", p.Target.Endpoint)
	if len(p.Operations) == 0 {
		b.WriteString("\nNo managed resources.\n")
	}
	for _, op := range p.Operations {
		label := style.Label(op.Action)
		if op.Action == "blocked" || op.deletes() {
			label = style.Warning(op.Action)
		}
		fmt.Fprintf(&b, "\n  %s  %s  (%s)", label, op.Key, op.Kind)
		if op.Ownership == "adopt" {
			b.WriteString("  adopted")
		}
		if op.ID != "" {
			b.WriteString("  " + op.ID)
		}
		if op.Version != "" {
			b.WriteString("  version " + op.Version)
		}
		if op.Role != "" {
			b.WriteString("  role " + op.Role)
		}
		if op.Kind == "project-user" {
			project := op.Project
			if project == "" {
				project = op.ProjectRef
			}
			if project != "" {
				b.WriteString("  project " + project)
			}
		}
		b.WriteByte('\n')
		if op.Origin != "" {
			fmt.Fprintf(&b, "    Source  %s\n", op.Origin)
		}
		if len(op.Depends) > 0 {
			fmt.Fprintf(&b, "    Requires  %s\n", strings.Join(op.Depends, ", "))
		}
		if len(op.Set) > 0 {
			fmt.Fprintf(&b, "    Set  %s\n", strings.Join(op.Set, ", "))
		}
		if len(op.Clear) > 0 {
			fmt.Fprintf(&b, "    Clear  %s\n", strings.Join(op.Clear, ", "))
		}
		for _, warning := range []string{op.Effect, strings.ReplaceAll(op.Reason, "_", " ")} {
			if warning != "" {
				fmt.Fprintf(&b, "    %s\n", style.Warning(warning))
			}
		}
		if op.Drift && op.Action != "blocked" {
			fmt.Fprintf(&b, "    %s\n", style.Warning("Override remote changes"))
		}
	}
	if p.Approval != "" {
		fmt.Fprintf(&b, "\n%s\n  %s\n", style.Label("Approval SHA-256"), p.Approval)
	}
	return b.String()
}
