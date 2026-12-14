package request

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/openai/openai-cli/internal/debugmiddleware"
	"github.com/urfave/cli/v3"
)

// ConfiguredCredentials collects current and overridden inputs for redacting local output.
// Never use this list to select the credential sent on a request.
func ConfiguredCredentials(root *cli.Command, lookup func(string) (string, bool)) []string {
	get := func(key string) string { value, _ := lookup(key); return value }
	secrets := []string{get("OPENAI_API_KEY"), get("OPENAI_ADMIN_KEY"), get("OPENAI_WEBHOOK_SECRET"),
		root.String("api-key"), root.String("admin-api-key"), root.String("webhook-secret")}
	for _, flag := range root.Flags {
		switch f := flag.(type) {
		case *RootRequestFlag:
			secrets = append(secrets, f.credentialInputs...)
		case *baseURLFlag:
			secrets = append(secrets, f.credentialInputs...)
		}
	}
	secrets = appendURLCredentials(secrets, get("OPENAI_BASE_URL"))
	secrets = appendURLCredentials(secrets, root.String("base-url"))
	for _, line := range root.StringSlice("header") {
		secrets = appendHeaderCredentials(secrets, line)
	}
	for line := range strings.SplitSeq(get("OPENAI_CUSTOM_HEADERS"), "\n") {
		secrets = appendHeaderCredentials(secrets, line)
	}
	return secrets
}

func appendURLCredentials(secrets []string, raw string) []string {
	endpoint, err := url.Parse(raw)
	if err != nil {
		return secrets
	}
	if endpoint.User != nil {
		password, _ := endpoint.User.Password()
		secrets = append(secrets, endpoint.User.Username(), password)
	}
	for name, values := range endpoint.Query() {
		switch strings.ToLower(name) {
		case "api_key", "api-key", "access_token", "token", "signature", "sig", "x-amz-signature", "x-goog-signature":
			secrets = append(secrets, values...)
		}
	}
	return secrets
}

func appendHeaderCredentials(secrets []string, line string) []string {
	name, value, ok := strings.Cut(line, ":")
	if !ok {
		return secrets
	}
	return debugmiddleware.AppendHeaderCredentials(secrets, name, value)
}

// SensitiveHeaderInputs includes every custom header before overrides. Only
// diagnostics and request IDs treat arbitrary header values as private.
func SensitiveHeaderInputs(root *cli.Command, lookup func(string) (string, bool)) (names, values []string) {
	add := func(line string) {
		if name, value, ok := strings.Cut(line, ":"); ok {
			names = append(names, strings.TrimSpace(name))
			values = append(values, strings.Trim(value, " \t"))
		}
	}
	for _, line := range root.StringSlice("header") {
		add(line)
	}
	custom, _ := lookup("OPENAI_CUSTOM_HEADERS")
	for line := range strings.SplitSeq(custom, "\n") {
		add(line)
	}
	return names, values
}

// ReflectsCredential protects identifiers without hiding unrelated values
// that happen to contain a short credential.
func ReflectsCredential(value string, credentials []string) bool {
	return debugmiddleware.ReflectsValue(value, credentials) || ContainsCredential(value, nil)
}

// Recognize long OpenAI key forms even when a user pasted one into a setting
// instead of a credential source. Short labels such as "sk-project" remain valid.
// Other credential formats are protected by comparing to the configured inputs.
var openAIKeyPattern = regexp.MustCompile(`(?:^|[^A-Za-z0-9])sk-(?:(?:proj|admin|svcacct)-[A-Za-z0-9_-]{32,}|[A-Za-z0-9]{32,})`)

func ContainsCredential(value string, secrets []string) bool {
	for _, secret := range secrets {
		// HTTP trims surrounding whitespace. Protect the usable value even when
		// a copied key includes a trailing space or tab in its configured source.
		if token := strings.TrimSpace(secret); token != "" && strings.Contains(value, token) {
			return true
		}
	}
	return strings.Contains(value, "sk-") && openAIKeyPattern.MatchString(value)
}
