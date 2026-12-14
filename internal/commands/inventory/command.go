package inventory

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"

	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/output"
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
	example := clihelp.Example{Description: "Inspect one project's supported metadata.", Command: "inventory --project-id proj_example"}
	if export {
		example = clihelp.Example{Description: "Export only file metadata as JSON.", Command: "inventory export --project-id proj_example --only files"}
	}
	return &cli.Command{
		Name: name, Usage: "Read selected project resource metadata with conservative redaction.", HideHelpCommand: true,
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "project-id", Usage: "Required literal project ID; must match any configured project context", OnlyOnce: true},
			&onlyFlag{&cli.StringSliceFlag{Name: "only", Usage: "Limit inventory to specific resources. Use commas (e.g. --only files,vector-stores) or repeat the flag."}},
		},
		Metadata: map[string]any{"help-content": clihelp.Content{
			Description: "Read-only metadata inventory. Default resources: " + strings.Join(rootSelectors(), ", ") + ". " +
				"Files and vector stores use an API key. Management resources use an Admin API key. " +
				"Use --only vector-store-files to discover stores and read file metadata (up to 1,000 additional requests). " +
				"Reads pages within fixed safety limits; permissions and visibility remain server-controlled. " +
				"Export writes a versioned, projected JSON report to stdout, including partial results; incomplete reports exit nonzero. " +
				"No resource contents, raw fields, key values, or effective/inherited access graph are exported. " +
				"No stdin, transformations, debug capture, or Authorization or method/route override headers. This is not a backup or transactional snapshot.",
			Examples: []clihelp.Example{example},
		}},
		Action: func(ctx context.Context, cmd *cli.Command) error { return run(ctx, cmd, policy, export) },
	}
}

func localError(message string) error { return &commands.LocalError{Message: message} }

func run(parent context.Context, cmd *cli.Command, policy Options, export bool) error {
	root := cmd.Root()
	if export {
		parentCommand := cmd.Lineage()[1]
		if parentCommand.IsSet("only") || parentCommand.IsSet("project-id") {
			return localError("Place --project-id and --only after export.")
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
	if export {
		if root.IsSet("format") && format != "json" {
			return localError("Inventory export writes JSON; omit --format or use --format json.")
		}
		format = "json"
	}
	if format != "text" && format != "json" {
		return localError("Inventory supports --format text or json.")
	}
	if !inventoryHeadersWithinBudget(root.StringSlice("header"), os.Getenv("OPENAI_CUSTOM_HEADERS")) {
		return localError("Inventory accepts at most 128 custom header entries and 32768 bytes.")
	}
	secrets := request.ConfiguredCredentials(root, os.LookupEnv)
	secrets = inventoryHeaderValues(secrets, root.StringSlice("header"), os.Getenv("OPENAI_CUSTOM_HEADERS"))
	target := cmd.String("project-id")
	if !strings.HasPrefix(target, "proj_") || !safeToken(target, secrets) {
		return localError("Inventory requires --project-id with a literal proj_ project ID.")
	}
	selected, err := selectedFamilies(cmd)
	if err != nil {
		return err
	}

	targetScope := scope{ProjectID: target, ProjectContext: "explicit_project_id", OrganizationContext: "implicit", Visibility: "caller_visible; not a transactional snapshot"}
	if resolved, ok := request.ConfiguredProjectContext(root); ok {
		if resolved.Project.Value != "" && resolved.Project.Value != target {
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
	read := inventoryPageReader(cmd, policy, target, headers, "")
	ctx, finishCollection, cleanup := inventoryInterruptContext(parent)
	defer cleanup()
	result := collectInventory(ctx, targetScope, selected, secrets, read)
	finishCollection()
	// Cancellation still gets a best-effort partial report. No cancelled context is
	// passed to a writer that would suppress that report before its first byte.
	writer := output.Writer{Context: context.WithoutCancel(ctx), Sink: root.Writer}
	if format == "json" {
		err = json.NewEncoder(writer).Encode(result)
	} else {
		_, err = writer.WriteString(textSummary(result, clihelp.DisplayInvocation(root), root.Writer))
	}
	if err != nil {
		return localError("Could not write inventory. Check the output file or pipe; output may be incomplete.")
	}
	if ctx.Err() != nil {
		return localError("Inventory canceled. Output may be incomplete; check the exit status before using it.")
	}
	if !result.Complete {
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
func inventoryPageReader(cmd *cli.Command, policy Options, target string, headers http.Header, projectKey string) readPage {
	// Only literal headers are accepted; no generic request input/file expansion.
	prepared := request.HeaderOptions(headers)
	base := policy.DefaultRequestOptions(cmd)
	base = append(base, option.WithMaxRetries(0), option.WithHTTPClient(request.DiagnosticClient(cmd.Root())))
	api := openai.NewClient(append(append([]option.RequestOption{}, base...), option.WithAdminAPIKey(""))...)
	admin := openai.NewClient(append(append([]option.RequestOption{}, base...), option.WithAPIKey(""))...)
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
			req.Header.Set("OpenAI-Project", target)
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
