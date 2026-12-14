package admin

import (
	"fmt"
	"io"

	"github.com/openai/openai-cli/internal/commands/inventory"
)

// Assignments are independent of resource evidence. An organization owner can
// have access even when a project has never held a file, store or API key.
type projectResources struct {
	ProjectID    string `json:"project_id"`
	APIKeys      string `json:"api_keys"`
	Files        string `json:"files"`
	VectorStores string `json:"vector_stores"`
	Status       string `json:"status"`
}

func anyPresent(states ...string) string {
	status := "missing"
	for _, state := range states {
		if state == "present" {
			return "present"
		}
		if state != "missing" {
			status = "unknown"
		}
	}
	return status
}

func (report *organizationAudit) recordResources(id, access, keys string, checks []inventory.StorageCheck) {
	*report.Health = append(*report.Health, projectHealthCheck{id, "project_access_or_keys", anyPresent(access, keys)})
	resources := projectResources{ProjectID: id, APIKeys: keys, Files: "unknown", VectorStores: "unknown"}
	for _, check := range checks {
		switch check.Resource {
		case "files":
			resources.Files = check.Status
		case "vector_stores":
			resources.VectorStores = check.Status
		}
		if check.Status == "unknown" {
			report.Unknown = append(report.Unknown, organizationAuditGap{
				Stage: "project_" + check.Resource, ProjectID: id, Reason: check.Reason, HTTPStatus: check.HTTPStatus,
			})
		}
	}
	resources.Status = anyPresent(resources.APIKeys, resources.Files, resources.VectorStores)
	*report.Resources = append(*report.Resources, resources)
}

func (resources projectResources) write(out io.Writer) error {
	if resources.Status == "missing" {
		_, err := fmt.Fprintf(out, "Project %s · No visible API keys, files or vector stores.\n", resources.ProjectID)
		return err
	}
	_, err := fmt.Fprintf(out, "Project %s · API keys: %s · Files: %s · Vector stores: %s\n", resources.ProjectID, resources.APIKeys, resources.Files, resources.VectorStores)
	return err
}
