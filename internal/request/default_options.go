package request

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

// AdminCredentialsRequiredMetadata identifies operations that require an admin key on the standard API.
const AdminCredentialsRequiredMetadata = "admin-credentials-required"

const BaseURLHTTPSRequired = " must use HTTPS, except for localhost or a loopback IP address"
const BaseURLHostRequired = " must be an absolute HTTP(S) URL with a valid host"

// ValidateBaseURL permits cleartext HTTP only for explicit local development endpoints.
// Use the same URL parser as the SDK, and never resolve DNS names to grant an exception.
func ValidateBaseURL(value, source string) error {
	if value == "" {
		return nil
	}
	endpoint, err := url.Parse(value)
	if err != nil {
		return errors.New(source + BaseURLHostRequired)
	}
	if endpoint.Scheme != "http" && endpoint.Scheme != "https" {
		return fmt.Errorf("%s %q is missing a scheme (expected http:// or https://)", source, value)
	}
	if endpoint.Hostname() == "" || endpoint.Opaque != "" {
		return errors.New(source + BaseURLHostRequired)
	}
	if port := endpoint.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return errors.New(source + BaseURLHostRequired)
		}
	}
	if endpoint.Scheme == "http" && !loopbackHost(endpoint) {
		return errors.New(source + BaseURLHTTPSRequired)
	}
	return nil
}

func loopbackHost(endpoint *url.URL) bool {
	host := endpoint.Hostname()
	localhost := strings.EqualFold(host, "localhost") && !strings.HasPrefix(endpoint.Host, "[")
	return localhost || net.ParseIP(host).IsLoopback()
}

func usesLoopbackHTTP(cmd *cli.Command) bool {
	baseURL := cmd.String("base-url")
	if baseURL == "" {
		baseURL = os.Getenv("OPENAI_BASE_URL")
	}
	endpoint, err := url.Parse(baseURL)
	return err == nil && endpoint.Scheme == "http" && loopbackHost(endpoint)
}

// DefaultOptions builds shared client configuration around caller-supplied middleware.
// Middleware order stays between CLI metadata and explicit request overrides.
func DefaultOptions(cmd *cli.Command, version string, middlewares ...option.Middleware) []option.RequestOption {
	opts := []option.RequestOption{
		option.WithHeader("User-Agent", fmt.Sprintf("OpenAI/CLI %s", version)),
		option.WithHeader("X-Stainless-Lang", "cli"),
		option.WithHeader("X-Stainless-Package-Version", version),
		option.WithHeader("X-Stainless-Runtime", "cli"),
		option.WithHeader("X-Stainless-CLI-Command", cmd.FullName()),
	}
	for _, middleware := range middlewares {
		opts = append(opts, option.WithMiddleware(middleware))
	}
	if cmd.IsSet("api-key") {
		opts = append(opts, option.WithAPIKey(cmd.String("api-key")))
	}
	if cmd.IsSet("admin-api-key") {
		opts = append(opts, option.WithAdminAPIKey(cmd.String("admin-api-key")))
	}
	// Endpoint request fields named project do not select the request context.
	root := cmd.Root()
	if selection, configured := ConfiguredProjectContext(root); configured {
		if selection.Organization.Source != "unset" {
			opts = append(opts, option.WithOrganization(selection.Organization.Value))
		}
		if selection.Project.Source != "unset" {
			opts = append(opts, option.WithProject(selection.Project.Value))
		}
	} else {
		if cmd.IsSet("organization") {
			opts = append(opts, option.WithOrganization(cmd.String("organization")))
		}
		if root.IsSet("project") {
			opts = append(opts, option.WithProject(root.String("project")))
		}
	}
	if cmd.IsSet("webhook-secret") {
		opts = append(opts, option.WithWebhookSecret(cmd.String("webhook-secret")))
	}

	if baseURL := cmd.String("base-url"); baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	if httpClient, ok := root.Metadata[MTLSHTTPClientMetadata].(*http.Client); ok {
		opts = append(opts, option.WithHTTPClient(httpClient))
	} else if usesLoopbackHTTP(cmd) {
		// Selecting a local HTTP endpoint opts into the SDK's direct transport.
		// It bypasses our single-attempt transport. Keep even reads out of its
		// idle pool because net/http can replay a later write on a reused connection.
		opts = append(opts,
			option.WithUnsafeAllowHTTP(),
			option.WithHTTPClient(newHTTPClient(cmd)),
			option.WithMiddleware(func(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
				req.Close = true
				return next(req)
			}),
		)
	}

	return opts
}

// newHTTPClient returns a private client and transport for per-command changes.
func newHTTPClient(cmd *cli.Command) *http.Client {
	configured, _ := cmd.Root().Metadata[MTLSHTTPClientMetadata].(*http.Client)
	client := http.Client{Transport: http.DefaultTransport}
	if configured != nil {
		client = *configured
	} else if usesLoopbackHTTP(cmd) {
		client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			// net/http creates a new request for each redirect.
			req.Close = via[0].Close
			return nil
		}
	}
	if transport, ok := client.Transport.(*http.Transport); ok {
		cloned := transport.Clone()
		if configured == nil {
			cloned.ResponseHeaderTimeout = openAISDKResponseHeaderTimeout
		}
		client.Transport = cloned
	}
	return &client
}
