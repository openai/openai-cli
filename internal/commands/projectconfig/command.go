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
				ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
				defer stop()
				if err := execute(ctx, cmd, defaults); err != nil {
					return &commands.LocalError{Message: err.Error()}
				}
				return nil
			}})
	}
	add("validate", "Check local configuration, references and pinned skill files offline.", "--file organization.yaml", file())
	add("bundle", "Fetch a GitHub skill at an immutable commit for offline use.", "--repo example/skills --revision 0123456789012345678901234567890123456789 --path skills/search --out search.bundle.json",
		flag("repo", "GitHub owner/repository."), flag("revision", "Full lowercase Git commit SHA."), flag("path", "Skill directory in the repository."), flag("out", "Create a new private bundle file."), toggle("private", "Use GH_TOKEN for this GitHub request."))
	add("plan", "Preview changes using read-only requests. Blocked previews exit nonzero.", "--file organization.yaml --out organization.plan.json",
		file(), flag("out", "Save a new plan for exact approval."), toggle("force", "Review changes despite detected remote drift."), toggle("upgrade", "Review a changed skill origin or bundle revision."), toggle("prune", "Review removal of owned resources missing from the source."), toggle("archive-projects", "With --prune, allow permanent project archival."), toggle("allow-credential-loss", "With --prune, allow deletion of vaults and their credentials."))
	add("apply", "Apply one approved plan. Resume the same plan after a partial run.", "--plan organization.plan.json --confirm PLAN_SHA256",
		flag("plan", "Read a saved plan."), flag("resume", "Resume this saved plan from private workspace state."), flag("confirm", "Exact approval SHA-256 printed by plan."), flag("resolve", "Only with --resume after independent inspection. Supply a verified resource ID, removed, or no-write."))
	admin.Commands = append(admin.Commands, group)
}

func execute(ctx context.Context, cmd *cli.Command, defaults policy) error {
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
	emit := func(value any, text string) error {
		w := output.Writer{Context: context.WithoutCancel(ctx), Sink: root.Writer}
		if root.String("format") == "json" {
			text = string(encoded(value))
		}
		if _, err := w.WriteString(text); err != nil {
			return errors.New("Could not write the configuration report. Check the output destination.")
		}
		return nil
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
		return emit(object{"status": "saved", "sha256": hash(data), "revision": b.Revision}, "Bundle SHA-256  "+hash(data)+"\n")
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
		data, err := (sources{root: rootDir, secrets: secrets}).read(filepath.Base(name))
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
		return emit(object{"status": "valid", "workspace": m.Workspace, "order": m.order, "inputs_sha256": m.fingerprint}, fmt.Sprintf("Valid configuration for %s\nOrder  %s\n", m.Workspace, strings.Join(m.order, ", ")))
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
		if err := emit(p, preview(p)); err != nil {
			return err
		}
		if p.Status != "ready" {
			return errors.New("Plan blocked. Resolve all reported conflicts before applying.")
		}
		return nil
	}
	x := run{api: a, source: m, plan: p, state: &st, save: storage.save}
	err = x.apply(ctx, cmd.String("confirm"), resume, cmd.String("resolve"))
	status := "applied"
	if err != nil {
		status = "stopped"
	}
	completed := 0
	if st.Plan == p.Approval {
		completed = st.Next
	}
	out := object{"status": status, "completed": completed, "total": len(p.Operations), "pending": st.Pending, "approval_sha256": p.Approval}
	message := fmt.Sprintf("Plan %s. Completed %d of %d operations.\n", status, completed, len(p.Operations))
	if st.Pending != nil {
		message += "Pending verification  " + st.Pending.Key + "  " + st.Pending.ID + "\n"
	}
	return errors.Join(err, emit(out, message))
}

func preview(p plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Plan %s  %s\nTarget  %s  %s  %s\n", p.Status, p.Target.Workspace, p.Target.Endpoint, p.Target.Organization, p.Target.Project)
	for _, op := range p.Operations {
		fmt.Fprintf(&b, "  %-10s %s  %s  %s", op.Action, op.Key, op.Kind, op.Ownership)
		for _, v := range []string{op.Project, op.ProjectRef, op.ID, op.Version, op.Role, op.Origin, op.Effect, op.Reason} {
			if v != "" {
				b.WriteString("  " + v)
			}
		}
		if op.Drift {
			b.WriteString("  remote drift")
		}
		if len(op.Set) > 0 {
			b.WriteString("  set " + strings.Join(op.Set, ", "))
		}
		if len(op.Clear) > 0 {
			b.WriteString("  clear " + strings.Join(op.Clear, ", "))
		}
		b.WriteByte('\n')
	}
	if p.Approval != "" {
		fmt.Fprintf(&b, "Approval SHA-256  %s\n", p.Approval)
	}
	return b.String()
}
