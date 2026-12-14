package request

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/openai/openai-go/v4/option"
	"github.com/urfave/cli/v3"
)

func NewRequestHeaderFlag() cli.Flag {
	return &HeaderFlag{Flag: requestflag.Flag[[]string]{
		Name:        "header",
		Aliases:     []string{"H"},
		Usage:       "Add a request header as 'Name: Value' (repeatable; last value wins; use OPENAI_CUSTOM_HEADERS for secrets)",
		HideDefault: true,
	}}
}

// HeaderFlag is the root-owned repeatable flag for literal request headers.
type HeaderFlag struct {
	requestflag.Flag[[]string]
}

func (*HeaderFlag) IsLocal() bool { return false }

// Headers parses literal header flags without echoing their values in errors.
func Headers(cmd *cli.Command) (http.Header, error) {
	headers := make(http.Header)
	for i, raw := range cmd.Root().StringSlice("header") {
		name, value, ok := strings.Cut(raw, ":")
		if !ok {
			return nil, fmt.Errorf("header %d: expected 'Name: Value'", i+1)
		}
		if name == "" {
			return nil, fmt.Errorf("header %d: name must not be empty", i+1)
		}
		for _, c := range name {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
				return nil, fmt.Errorf("header %d: invalid character in name", i+1)
			}
		}
		for _, c := range []byte(value) {
			if c < ' ' && c != '\t' || c == 0x7f {
				return nil, fmt.Errorf("header %d: invalid control character in value", i+1)
			}
		}
		headers.Set(name, strings.Trim(value, " \t"))
	}
	return headers, nil
}

// HeaderOptions applies the last literal value after all inherited defaults.
func HeaderOptions(headers http.Header) []option.RequestOption {
	opts := make([]option.RequestOption, 0, len(headers))
	for name, values := range headers {
		opts = append(opts, option.WithHeader(name, values[0]))
	}
	return opts
}

// IsGatewayCredentialHeader recognizes common alternatives to Authorization
// when a request must use a separate credential.
func IsGatewayCredentialHeader(name string) bool {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), "_", "-")) {
	case "api-key", "x-api-key", "x-auth-token", "x-authorization", "x-token", "x-access-token", "proxy-authorization":
		return true
	}
	return false
}

// IsRouteOverrideHeader identifies method and path overrides on read-only requests.
func IsRouteOverrideHeader(name string) bool {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(name), "_", "-")) {
	case "x-http-method-override", "x-http-method", "x-method-override", "x-original-url", "x-rewrite-url":
		return true
	}
	return false
}

// AppendPrivateHeaderValues conservatively protects user-supplied header values
// from being reflected in projected identifiers. Project context is explicit.
func AppendPrivateHeaderValues(secrets, headers []string, inherited string) []string {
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
