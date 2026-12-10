package auth

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
	"golang.org/x/net/http/httpguts"
)

// This budget applies only to the diagnostic. Ordinary model lists retain
// their existing response handling, regardless of size.
const doctorInspectionBytes = 1 << 20
const doctorTimeout = 5 * time.Second

type doctorReason string

func onlineResult(reason doctorReason, code int, detail string) doctorCheck {
	status := "error"
	switch reason {
	case "listed":
		status = "ok"
	case "not_configured":
		status = "skipped"
	}
	const operation = "GET /models"
	prefix := operation
	if reason == "proxy" && code != 0 {
		prefix += fmt.Sprintf(" blocked by proxy (HTTP %d)", code)
	} else if code != 0 {
		prefix += fmt.Sprintf(" (HTTP %d)", code)
	}
	return doctorCheck{Name: "online", Status: status, Operation: operation, HTTPStatus: code, Reason: reason, Detail: prefix + ". " + detail}
}

func probeModels(ctx context.Context, cmd *cli.Command, config authConfiguration, defaults func(*cli.Command) []option.RequestOption) (doctorCheck, error) {
	endpoint := config.endpoint
	if endpoint.User != nil || endpoint.RawQuery != "" || endpoint.ForceQuery || endpoint.Fragment != "" || request.ContainsCredential(endpoint.Path, config.secrets) {
		return doctorCheck{}, &commands.LocalError{Message: "For --online, use a trusted base URL without credentials, a query, or a fragment."}
	}
	if !config.api.Configured {
		return onlineResult("not_configured", 0, "Not attempted. Configure an API credential for this endpoint."), nil
	}
	root := cmd.Root()
	// Local commands bypass the normal request setup. Only this explicit
	// probe may open mTLS files. A pipe or device could block indefinitely.
	for _, flag := range []string{request.MTLSClientCertFileFlag, request.MTLSClientKeyFileFlag} {
		if path := root.String(flag); path != "" {
			if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
				return doctorCheck{}, &commands.LocalError{Message: "Check --" + flag + ". Use a readable, regular PEM file."}
			}
		}
	}
	if _, err := request.ConfigureMTLS(ctx, root); err != nil {
		return doctorCheck{}, &commands.LocalError{Message: err.Error() + "."}
	}

	// Apply the same SDK defaults and literal overrides as models list.
	// Skip stdin, debug dumps and pagination. Never pass SDK errors into
	// the ordinary API error renderer, even as a wrapped cause.
	client := openai.NewClient(defaults(cmd)...)
	options := request.ProjectContextOptions(config.selection)
	options = append(options, request.HeaderOptions(config.literal)...)
	var res *http.Response
	options = append(options, option.WithMaxRetries(0), option.WithHTTPClient(request.DiagnosticClient(root)),
		option.WithMiddleware(doctorReadOnly), option.WithResponseBodyInto(&res))
	probe, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	_, err := client.Models.List(probe, options...)
	if res != nil {
		defer res.Body.Close()
	}
	if ctx.Err() != nil {
		return doctorCheck{}, ctx.Err()
	}
	if res != nil && res.StatusCode != http.StatusOK {
		return doctorHTTPResult(res.StatusCode, config.api.Source), nil
	}
	if err != nil {
		var invalid *commands.LocalError
		if errors.As(err, &invalid) {
			return doctorCheck{}, invalid
		}
		return doctorTransportResult(err), nil
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, doctorInspectionBytes+1))
	if ctx.Err() != nil {
		return doctorCheck{}, ctx.Err()
	}
	if probe.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return onlineResult("timeout", res.StatusCode, "The response timed out. Check the proxy and endpoint latency."), nil
	}
	if len(body) > doctorInspectionBytes {
		return onlineResult("inconclusive", res.StatusCode, "Inconclusive. The response exceeded 1 MiB. Check model listing separately."), nil
	}
	if err != nil || !modelsEnvelope(body) {
		return onlineResult("inconclusive", res.StatusCode, "Inconclusive. Expected a model list. Check the base URL and proxy for a login page or invalid response."), nil
	}
	return onlineResult("listed", res.StatusCode, "Received a model list. Other permissions, inference, quota and service health remain untested."), nil
}

func doctorReadOnly(req *http.Request, next option.MiddlewareNext) (*http.Response, error) {
	for name, values := range req.Header {
		switch strings.ToLower(strings.ReplaceAll(name, "_", "-")) {
		case "x-http-method-override", "x-http-method", "x-method-override", "x-original-url", "x-rewrite-url":
			return nil, &commands.LocalError{Message: "Remove method or route override headers before using --online."}
		}
		for _, value := range values {
			if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) {
				return nil, &commands.LocalError{Message: "Invalid request header. Check OPENAI_CUSTOM_HEADERS, credential and project settings."}
			}
		}
	}
	if auth := strings.TrimSpace(req.Header.Get("Authorization")); auth == "" || strings.EqualFold(auth, "Bearer") {
		return nil, &commands.LocalError{Message: "Empty authorization. Check your API key and Authorization overrides."}
	}
	res, err := request.CloseLoopbackConnection(req, next)
	// Even with a raw response destination, the SDK reads error bodies in
	// full. Only the status is needed. Do not decode or log upstream errors.
	if err == nil && res.StatusCode != http.StatusOK {
		res.Body.Close()
		res.Body = http.NoBody
	}
	return res, err
}

// Check one complete JSON object, including duplicate keys that ordinary
// struct decoding would silently overwrite. Never retain model identifiers.
func modelsEnvelope(body []byte) bool {
	if !utf8.Valid(body) || !json.Valid(body) {
		return false
	}
	fields := doctorObject(gjson.ParseBytes(body))
	if fields["object"].Str != "list" || !fields["data"].IsArray() || fields["error"].Exists() {
		return false
	}
	valid := true
	fields["data"].ForEach(func(_, item gjson.Result) bool {
		model := doctorObject(item)
		kind := model["object"]
		valid = strings.TrimSpace(model["id"].Str) != "" && (!kind.Exists() || kind.Str == "model")
		return valid
	})
	return valid
}

func doctorObject(value gjson.Result) map[string]gjson.Result {
	if !value.IsObject() {
		return nil
	}
	fields := make(map[string]gjson.Result)
	value.ForEach(func(key, field gjson.Result) bool {
		if _, duplicate := fields[key.Str]; duplicate {
			fields = nil
			return false
		}
		fields[key.Str] = field
		return true
	})
	return fields
}

func doctorHTTPResult(code int, source string) doctorCheck {
	switch code {
	case http.StatusUnauthorized:
		return onlineResult("authentication", code, "Cause unknown. Review the credential source ("+sourceLabel(source)+"), the selected organization and project, and any applicable access or IP policies.")
	case http.StatusForbidden:
		return onlineResult("denied", code, "Model listing denied. Check model read access for the selected project and organization.")
	case http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return onlineResult("unsupported", code, "Model listing may be unsupported. Check the base URL path and endpoint documentation.")
	case http.StatusProxyAuthRequired:
		return onlineResult("proxy", code, "Check proxy authentication and HTTPS_PROXY.")
	case http.StatusTooManyRequests:
		return onlineResult("rate_limit_or_quota", code, "Cause unknown. Check rate limits, remaining quota, and spend limits before retrying.")
	}
	switch {
	case code >= 300 && code < 400:
		return onlineResult("redirect", code, "No redirect followed. Check the final trusted API base URL.")
	case code >= 500 && code < 600:
		return onlineResult("server", code, "Server error. Retry later and check the endpoint's status page.")
	default:
		return onlineResult("inconclusive", code, "Unexpected status. Check the API route and request headers.")
	}
}

func doctorTransportResult(err error) doctorCheck {
	var proxy *request.ProxyError
	var op *net.OpError
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	var timeout net.Error
	var target *url.Error
	switch {
	case errors.As(err, &target) && strings.HasPrefix(target.Err.Error(), "failed to parse Location header"):
		return onlineResult("redirect", 0, "Invalid redirect. Check the final trusted API base URL.")
	case errors.As(err, &proxy):
		return onlineResult("proxy", proxy.Status, "Check HTTPS_PROXY, proxy authentication and NO_PROXY. Mutual TLS cannot use an HTTPS proxy.")
	case errors.As(err, &op) && op.Op == "proxyconnect":
		return onlineResult("proxy", 0, "Cannot connect to the proxy. Check HTTPS_PROXY and NO_PROXY.")
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()):
		return onlineResult("timeout", 0, "No response within five seconds. Check endpoint and proxy connectivity.")
	case errors.As(err, &dns):
		return onlineResult("dns", 0, "Name lookup failed. Check DNS and the base URL host.")
	case errors.As(err, &cert), errors.As(err, &record), errors.Is(err, http.ErrSchemeMismatch):
		return onlineResult("tls", 0, "TLS verification failed. Check the hostname, certificate chain and trusted CA settings.")
	case errors.As(err, &op) && op.Op == "remote error" && strings.HasPrefix(op.Err.Error(), "tls:"):
		return onlineResult("tls", 0, "TLS handshake failed. Check the server's TLS and client certificate requirements.")
	default:
		return onlineResult("connection", 0, "Connection failed. Check the base URL, port, firewall and proxy settings.")
	}
}
