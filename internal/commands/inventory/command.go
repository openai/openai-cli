package inventory

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// Options supplies existing application request policy, with no output transform.
type Options struct {
	DefaultRequestOptions func(*cli.Command) []option.RequestOption
}

func Register(root *cli.Command, policy Options) {
	if root.Command("inventory") != nil {
		return
	}
	command := newCommand("inventory", policy, false)
	command.Commands = []*cli.Command{newCommand("export", policy, true)}
	root.Commands = append(root.Commands, command)
}

func newCommand(name string, policy Options, export bool) *cli.Command {
	formats := []string{"text", "json", "yaml"}
	usage := "Compare project storage, access and limits without making changes."
	examples := []clihelp.Example{
		{Description: "Count files and vector stores in one project.", Command: "inventory --project-id proj_example --only files,vector-stores"},
		{Description: "Count active and archived projects.", Command: "inventory --all-projects --only project"},
	}
	if export {
		formats = formats[1:]
		usage = "Export resource IDs, selected details and any incomplete results as JSON or YAML."
		examples = []clihelp.Example{{Description: "Export only file metadata as JSON.", Command: "inventory export --project-id proj_example --only files"}}
	}
	return &cli.Command{
		Name: name, Usage: usage, HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "project-id", Usage: "Inspect one project. Its ID must match any configured project.", OnlyOnce: true},
			&cli.StringSliceFlag{Name: "projects", Usage: "Inspect these project IDs in order. Separate IDs with commas or repeat the flag."},
			&cli.BoolFlag{Name: "all-projects", Usage: "Discover all visible projects, including archived projects, with an Admin API key."},
			&onlyFlag{&cli.StringSliceFlag{Name: "only", Usage: "Limit inventory to specific resources. Use commas (e.g. --only files,vector-stores) or repeat the flag."}},
		},
		Metadata: map[string]any{
			"completion-root-flag-values": map[string][]string{"format": formats},
			"help-content": clihelp.Content{
				Description: "Choose --project-id, --projects or --all-projects. Clear the configured project before comparing projects.\n\n" +
					"Files and vector stores use a project API key. Other checks use an Admin API key. The default report needs both.",
				Examples: examples,
				Notes: "Default resources: " + strings.Join(rootSelectors(), ", ") + ".\n\n" +
					"Use --only vector-store-files to count file attachments (up to 1,000 extra requests). The export includes store IDs. " +
					"Permissions and page limits can leave results incomplete. Incomplete reports exit nonzero.\n\n" +
					"Export defaults to JSON. Use --format yaml for YAML. Reports omit contents, raw fields, key values and inherited access. " +
					"Resources can change during a read. You cannot restore a project from an export.\n\n" +
					"Inventory does not support stdin, transformations, debug capture or headers that override authorization, method or route.",
			}},
		Action: func(ctx context.Context, cmd *cli.Command) error { return run(ctx, cmd, policy, export) },
	}
}

func localError(message string) error { return &commands.LocalError{Message: message} }

func run(parent context.Context, cmd *cli.Command, policy Options, export bool) error {
	root := cmd.Root()
	if export {
		parentCommand := cmd.Lineage()[1]
		if parentCommand.IsSet("only") || parentCommand.IsSet("project-id") || parentCommand.IsSet("projects") || parentCommand.IsSet("all-projects") {
			return localError("Place inventory selectors after export.")
		}
	}
	if cmd.Args().Present() {
		return localError("Inventory takes no positional arguments.")
	}
	if unsupportedInventoryInput(cmd) {
		return localError("Inventory does not support debug capture, request files, transforms, or raw output.")
	}
	format := root.String("format")
	if format == "" || format == "auto" {
		format = "text"
	}
	if export && format != "yaml" {
		if root.IsSet("format") && format != "json" {
			return localError("Inventory export supports --format json or yaml.")
		}
		format = "json"
	}
	if format != "text" && format != "json" && format != "yaml" {
		return localError("Inventory supports --format text, json or yaml.")
	}
	if !inventoryHeadersWithinBudget(root.StringSlice("header"), os.Getenv("OPENAI_CUSTOM_HEADERS")) {
		return localError("Inventory accepts at most 128 custom header entries and 32768 bytes.")
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	secrets = inventoryHeaderValues(secrets, root.StringSlice("header"), os.Getenv("OPENAI_CUSTOM_HEADERS"))
	targets, err := selectProjects(cmd, secrets)
	if err != nil {
		return err
	}
	selected, err := selectedFamilies(cmd)
	if err != nil {
		return err
	}

	targetScope := scope{ProjectContext: targets.mode, OrganizationContext: "implicit", Visibility: "caller_visible; not a transactional snapshot"}
	if resolved, ok := request.ConfiguredProjectContext(root); ok {
		if resolved.Project.Value != "" && (targets.multi() || resolved.Project.Value != targets.projects[0].id) {
			return localError("Inventory project ID conflicts with the effective request project. Align project settings and literal headers.")
		}
		if resolved.Organization.Value != "" {
			targetScope.OrganizationContext = "configured"
		}
	}
	headers, err := inventoryHeaders(cmd)
	if err != nil {
		return err
	}
	reader := inventoryPageReader(cmd, policy, headers, "")
	complete, err := writeReports(parent, root, targets, targetScope, selected, secrets, reader, format)
	if err != nil {
		return err
	}
	if !complete {
		if format == "text" {
			return localError("Inventory incomplete.")
		}
		return localError("Inventory incomplete. Inspect per-family status; retained items are only the validated pages. Check credentials, permissions, and connectivity before retrying.")
	}
	return nil
}

func unsupportedInventoryInput(cmd *cli.Command) bool {
	root := cmd.Root()
	for _, name := range []string{"debug", "debug-body", "debug-sse", "debug-event-timing", "debug-max-bytes", "debug-max-events", "transform", "raw-output", "request-file"} {
		if root.IsSet(name) || cmd.IsSet(name) {
			return true
		}
	}
	return false
}

func inventoryHeaders(cmd *cli.Command) (http.Header, error) {
	headers, err := request.Headers(cmd)
	if err != nil {
		return nil, localError("Inventory request headers are invalid.")
	}
	for name := range headers {
		if request.IsRouteOverrideHeader(name) {
			return nil, localError("Inventory does not support method or route override headers.")
		}
	}
	if _, ok := headers["Authorization"]; ok {
		return nil, localError("Inventory requires separate API/admin credentials; Authorization header overrides are unsupported.")
	}
	for line := range strings.SplitSeq(os.Getenv("OPENAI_CUSTOM_HEADERS"), "\n") {
		name, _, ok := strings.Cut(line, ":")
		if ok && request.IsRouteOverrideHeader(name) {
			return nil, localError("Inventory does not support method or route override headers.")
		}
		if ok && strings.EqualFold(strings.TrimSpace(name), "Authorization") {
			return nil, localError("Inventory requires separate API/admin credentials; Authorization header overrides are unsupported.")
		}
	}
	return headers, nil
}

// A storage-only caller pins the final Authorization header to a separate
// project key. Full inventory also supports admin reads and custom gateways.
func inventoryPageReader(cmd *cli.Command, policy Options, headers http.Header, projectKey string) func(string) readPage {
	// Only literal headers are accepted; no generic request input/file expansion.
	prepared := request.HeaderOptions(headers)
	base := policy.DefaultRequestOptions(cmd)
	base = append(base, option.WithMaxRetries(0), option.WithHTTPClient(request.DiagnosticClient(cmd.Root())))
	api := openai.NewClient(append(append([]option.RequestOption{}, base...), option.WithAdminAPIKey(""))...)
	admin := openai.NewClient(append(append([]option.RequestOption{}, base...), option.WithAPIKey(""))...)
	return func(target string) readPage {
		return func(ctx context.Context, f family, path string, query url.Values) (*http.Response, error) {
			var response *http.Response
			opts := append([]option.RequestOption{}, prepared...)
			opts = append(opts, option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
				// Enforce scope against the final request, after all flag/environment headers.
				for name := range req.Header {
					if request.IsRouteOverrideHeader(name) {
						return nil, errInvalid
					}
				}
				if req.Method != http.MethodGet || (req.Header.Get("OpenAI-Project") != "" && req.Header.Get("OpenAI-Project") != target) {
					return nil, errInvalid
				}
				if projectKey != "" && (f.admin || len(req.Header.Values("Authorization")) != 1 || req.Header.Get("Authorization") != "Bearer "+projectKey) {
					return nil, errInvalid
				}
				if target != "" {
					req.Header.Set("OpenAI-Project", target)
				}
				req.URL.RawQuery = query.Encode()
				response, err := next(req)
				// The SDK otherwise buffers error bodies. Only the status is relevant here.
				if response != nil && response.StatusCode != http.StatusOK && response.Body != nil {
					_ = response.Body.Close()
					response.Body = http.NoBody
				}
				return response, err
			}))
			client := api
			if f.admin {
				client = admin
			}
			err := client.Get(ctx, path, nil, &response, opts...)
			return response, err
		}
	}

}

// inventoryInterruptContext limits the SIGINT handler to collection.
// During output, an interrupt can terminate a blocked sink normally.
func inventoryInterruptContext(parent context.Context) (context.Context, func(), func()) {
	ctx, cancel := context.WithCancel(parent)
	interrupts := make(chan os.Signal, 1)
	release := make(chan struct{})
	done := make(chan struct{})
	signal.Notify(interrupts, os.Interrupt)
	go func() {
		defer close(done)
		select {
		case <-interrupts:
			cancel()
		case <-ctx.Done():
		case <-release:
		}
	}()
	finish := func() {
		signal.Stop(interrupts)
		close(release)
		<-done
		// Honor an interrupt delivered just before the handler was stopped.
		select {
		case <-interrupts:
			cancel()
		default:
		}
	}
	cleanup := func() {
		signal.Stop(interrupts)
		cancel()
	}
	return ctx, finish, cleanup
}

// inventoryHeaderValues conservatively protects user-supplied header values
// from being reflected in projected identifiers. Project context is explicit.
func inventoryHeaderValues(secrets, headers []string, inherited string) []string {
	lines := append([]string(nil), headers...)
	lines = append(lines, strings.Split(inherited, "\n")...)
	for _, line := range lines {
		name, value, ok := strings.Cut(line, ":")
		if !ok || strings.EqualFold(strings.TrimSpace(name), "OpenAI-Project") {
			continue
		}
		if value = strings.TrimSpace(value); value != "" {
			secrets = append(secrets, value)
		}
	}
	return secrets
}

// inventoryHeadersWithinBudget bounds the custom values used in identifier checks.
func inventoryHeadersWithinBudget(headers []string, inherited string) bool {
	const maxCount = 128
	const maxBytes = 32 << 10
	if len(headers) > maxCount || len(inherited) > maxBytes {
		return false
	}
	total := len(inherited)
	for _, header := range headers {
		if len(header) > maxBytes-total {
			return false
		}
		total += len(header)
	}
	count := len(headers)
	for _, line := range strings.Split(inherited, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
			if count > maxCount {
				return false
			}
		}
	}
	return true
}
