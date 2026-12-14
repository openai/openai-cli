package debugmiddleware

import (
	"encoding/base64"
	"net/http"
	"strings"
	"unicode"
)

// AppendHeaderCredentials collects both raw and parsed credential values.
// A response can reflect one cookie or a decoded Basic password by itself.
func AppendHeaderCredentials(secrets []string, name, value string) []string {
	value = strings.Trim(value, " \t")
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "authorization", "proxy-authorization":
		secrets = append(secrets, value)
		value = strings.TrimLeftFunc(value, unicode.IsSpace)
		if i := strings.IndexAny(value, " \t"); i >= 0 {
			token := strings.Trim(value[i:], " \t")
			secrets = append(secrets, token)
			if strings.EqualFold(value[:i], "Basic") {
				token = strings.TrimSpace(token)
				if decoded, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(token, "=")); err == nil {
					if user, password, ok := strings.Cut(string(decoded), ":"); ok {
						secrets = append(secrets, user, password)
					}
				}
			}
		}
	case "cookie":
		secrets = append(secrets, value)
		req := http.Request{Header: http.Header{"Cookie": {strings.TrimSpace(value)}}}
		for _, cookie := range req.Cookies() {
			secrets = append(secrets, cookie.Value)
		}
	case "set-cookie":
		secrets = append(secrets, value)
		if cookie, err := http.ParseSetCookie(strings.TrimSpace(value)); err == nil {
			secrets = append(secrets, cookie.Value)
		}
	case "api-key", "x-api-key":
		secrets = append(secrets, value)
	}
	return secrets
}
