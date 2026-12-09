package admin

import (
	"net/http"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// Use the same short-token rule for decoded credentials from request settings.
// A short test key can occur inside an unrelated ID, path or email address.
func containsConfiguredAdminCredential(value string, credentials []string) bool {
	for _, raw := range credentials {
		token := strings.TrimSpace(raw)
		if token != "" && (value == token || (len(token) >= 8 && strings.Contains(value, token))) {
			return true
		}
	}
	return request.ContainsCredential(value, nil)
}

// Reject credentials accidentally pasted into a prompt or reflected as IDs by a
// custom endpoint. Never interpolate the matching value into an error.
func containsAdminCredential(cmd *cli.Command, value string) bool {
	matches := func(secret string) bool {
		// Short custom credentials can also be ordinary substrings of an ID or
		// email. Mask exact matches; look for longer credentials inside values.
		return secret != "" && (value == secret || (len(secret) >= 8 && strings.Contains(value, secret)))
	}
	for _, setting := range []struct{ flag, env string }{
		{"api-key", "OPENAI_API_KEY"},
		{"admin-api-key", "OPENAI_ADMIN_KEY"},
		{"webhook-secret", "OPENAI_WEBHOOK_SECRET"},
	} {
		for _, key := range []string{cmd.Root().String(setting.flag), os.Getenv(setting.env)} {
			if matches(key) {
				return true
			}
		}
	}
	headerLines := strings.Split(os.Getenv("OPENAI_CUSTOM_HEADERS"), "\n")
	headerLines = append(headerLines, cmd.Root().StringSlice("header")...)
	for _, line := range headerLines {
		name, raw, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		raw = strings.TrimSpace(raw)
		switch http.CanonicalHeaderKey(strings.TrimSpace(name)) {
		case "Authorization", "Proxy-Authorization":
			fields := strings.Fields(raw)
			if len(fields) > 0 && matches(fields[len(fields)-1]) {
				return true
			}
		case "Api-Key", "X-Api-Key":
			if matches(raw) {
				return true
			}
		case "Cookie":
			req := http.Request{Header: http.Header{"Cookie": {raw}}}
			for _, cookie := range req.Cookies() {
				if matches(cookie.Value) {
					return true
				}
			}
		}
	}
	return false
}
