package request

import (
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/openai/openai-go/v4/option"
)

type redirectError string

func (e redirectError) Error() string { return string(e) }

const errRedirectOrigin redirectError = "redirect must stay on the original request origin"

// net/http returns a closed response and a url.Error containing Location on
// redirect rejection. Keep the response so the SDK won't treat this as a
// connection failure, but ignore retry instructions and omit the destination.
func handleRedirectError(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	res, err := next(req)
	var failure *url.Error
	var rejected redirectError
	if err != nil && errors.As(err, &failure) && errors.As(failure.Err, &rejected) {
		if res != nil {
			res.Header.Del("X-Should-Retry")
		}
		// The CLI uses the operation to identify potentially applied writes.
		return res, &url.Error{Op: failure.Op, Err: rejected}
	}
	return res, err
}

// Compare every redirect to the initial request, including after a relative hop.
func checkRequestRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || !sameURLOrigin(req.URL, via[0].URL) {
		return errRedirectOrigin
	}
	if len(via) >= 10 {
		return redirectError("stopped after 10 redirects")
	}
	return nil
}

func sameURLOrigin(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) &&
		sameOriginHost(left.Hostname(), right.Hostname()) &&
		effectiveURLPort(left) == effectiveURLPort(right)
}

func effectiveURLPort(parsedURL *url.URL) string {
	if port := parsedURL.Port(); port != "" {
		return port
	}
	if strings.EqualFold(parsedURL.Scheme, "https") {
		return "443"
	}
	if strings.EqualFold(parsedURL.Scheme, "http") {
		return "80"
	}
	return ""
}

// sameOriginHost folds only ASCII letters. Unicode case folding can equate
// names with different DNS lookups or HTTP authorities. IPv6 zone identifiers
// name local interfaces and must match exactly.
func sameOriginHost(a, b string) bool {
	if a == "" || len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		if a[i] == '%' {
			return a[i:] == b[i:]
		}
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
