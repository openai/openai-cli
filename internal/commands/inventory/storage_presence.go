package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/openai/openai-cli/internal/request"
	"github.com/urfave/cli/v3"
)

// StorageCheck reports presence only. No file or vector store metadata escapes.
type StorageCheck struct {
	Resource   string
	Status     string
	Reason     string
	HTTPStatus int
}

// CheckStorage probes one page per storage family. Audit runs with an Admin
// key, so a separate project key and a matching project context are required.
func CheckStorage(ctx context.Context, cmd *cli.Command, policy Options, projectID string) []StorageCheck {
	c, reason := storageCollector(cmd, policy, projectID)
	checks := make([]StorageCheck, 0, 2)
	for _, f := range families {
		if f.name != "files" && f.name != "vector_stores" {
			continue
		}
		check := StorageCheck{Resource: f.name, Status: "unknown", Reason: reason}
		if reason == "" {
			f.presenceOnly = true
			page, status, err := c.readWithin(ctx, pageReadTimeout, f, projectID, f.path, url.Values{"limit": {"1"}})
			switch {
			case err != nil || status != http.StatusOK:
				check.Reason = storageReadFailure(status, err)
				if status != http.StatusOK {
					check.HTTPStatus = status
				}
			case len(page.items) == 1:
				check.Status = "present"
			default:
				check.Status = "missing"
			}
		}
		checks = append(checks, check)
	}
	return checks
}

func storageCollector(cmd *cli.Command, policy Options, projectID string) (collector, string) {
	root := cmd.Root()
	inherited := os.Getenv("OPENAI_CUSTOM_HEADERS")
	if unsupportedInventoryInput(cmd) || !inventoryHeadersWithinBudget(root.StringSlice("header"), inherited) {
		return collector{}, "unsupported_context"
	}
	headers, err := inventoryHeaders(cmd)
	if err != nil {
		return collector{}, "unsupported_context"
	}
	// Never forward an Admin key carried by a gateway or custom header.
	admin := []string{cmd.String("admin-api-key"), os.Getenv("OPENAI_ADMIN_KEY")}
	for _, source := range []http.Header{headers, request.EnvironmentHeaders(inherited)} {
		for name := range source {
			canonical := http.CanonicalHeaderKey(strings.ReplaceAll(name, "_", "-"))
			// A gateway can normalize underscores and create a second scope.
			if strings.Contains(name, "_") && (canonical == "Openai-Project" || canonical == "Openai-Organization") {
				return collector{}, "unsupported_context"
			}
			if request.IsGatewayCredentialHeader(name) || request.ContainsCredential(source.Get(name), admin) {
				return collector{}, "unsupported_context"
			}
		}
	}
	secrets := request.AppendPrivateHeaderValues(request.ConfiguredCredentials(root, os.LookupEnv), root.StringSlice("header"), inherited)
	if !strings.HasPrefix(projectID, "proj_") || !safeToken(projectID, secrets) {
		return collector{}, "unsupported_context"
	}
	if selection, ok := request.ConfiguredProjectContext(root); ok && selection.Project.Value != "" && selection.Project.Value != projectID {
		return collector{}, "project_context_conflict"
	}
	key := os.Getenv("OPENAI_API_KEY")
	if cmd.IsSet("api-key") {
		key = cmd.String("api-key")
	}
	if key == "" || strings.TrimSpace(key) != key || strings.HasPrefix(strings.ToLower(key), "sk-admin-") ||
		key == strings.TrimSpace(admin[0]) || key == strings.TrimSpace(admin[1]) {
		return collector{}, "project_credential_required"
	}
	reader := inventoryPageReader(cmd, policy, headers, key)
	return collector{read: reader(projectID), secrets: secrets}, ""
}

func storageReadFailure(status int, err error) string {
	switch status {
	case http.StatusUnauthorized:
		return "authentication_rejected"
	case http.StatusForbidden:
		return "access_denied"
	case http.StatusNotFound:
		return "not_found"
	case http.StatusMethodNotAllowed, http.StatusNotImplemented:
		return "unsupported"
	case http.StatusOK:
		if errors.Is(err, errInvalid) || errors.Is(err, errLimit) {
			return "invalid_page"
		}
	}
	return "request_failed"
}

// Storage lists may omit project_id. Explicit scope must match the request
// on both the envelope and any item, even when no records are returned.
func storageProjectMatches(fields map[string]json.RawMessage, project string) bool {
	raw, present := fields["project_id"]
	if !present {
		return true
	}
	id, ok := stringField(raw)
	return ok && id == project
}

// An empty list with conflicting pagination metadata cannot prove absence.
func validStorageEnvelope(fields map[string]json.RawMessage, items []map[string]any, project string) bool {
	if !storageProjectMatches(fields, project) {
		return false
	}
	if _, failed := fields["error"]; failed || len(fields["next"]) > 0 && string(fields["next"]) != "null" {
		return false
	}
	for _, key := range []string{"first_id", "last_id"} {
		if raw := fields[key]; len(raw) != 0 && string(raw) != "null" {
			id, ok := stringField(raw)
			if !ok || len(items) != 1 || id != items[0]["id"] {
				return false
			}
		}
	}
	return true
}
