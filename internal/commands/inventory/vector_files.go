package inventory

import "context"

// This child family is explicit opt-in and is not part of the default root-list registry.
var vectorFilesFamily = family{
	name:    "vector_store_files",
	object:  "vector_store.file",
	id:      "id",
	numbers: []string{"usage_bytes", "created_at"},
	tokens:  []string{"vector_store_id"},
	enums:   map[string]string{"status": "in_progress completed cancelled failed"},
}

const maxVectorFileReadAttempts = 1000

type vectorParentDiscovery struct {
	Complete bool   `json:"complete"`
	Status   string `json:"status"`
	Pages    int    `json:"pages"`
}

type vectorParentResult struct {
	ID       string `json:"id,omitempty"`
	Complete bool   `json:"complete"`
	Status   string `json:"status"`
	Pages    int    `json:"pages"`

	Items      int `json:"items"`
	HTTPStatus int `json:"http_status,omitempty"`
}

func (c *collector) vectorFiles(ctx context.Context, parent familyResult) familyResult {
	parents := []vectorParentResult{}
	unattempted := len(parent.Items)
	result := familyResult{Name: vectorFilesFamily.name, Selected: true, Status: "parent_discovery_incomplete", Items: []map[string]any{}, ParentDiscovery: &vectorParentDiscovery{Complete: parent.Complete, Status: parent.Status, Pages: parent.Pages}, Parents: &parents, UnattemptedParents: &unattempted}
	if parent.Complete {
		result.Complete = true
		result.Status = "complete"
	}
	remaining := maxVectorFileReadAttempts
	for _, item := range parent.Items {
		if ctx.Err() != nil {
			result.Complete = false
			result.Status = "cancelled"
			break
		}
		if remaining == 0 || c.full() {
			result.Complete = false
			result.Status = "limit_reached"
			break
		}
		id, ok := item["id"].(string)
		if !ok || !safeToken(id, c.secrets) {
			result.Complete = false
			result.Status = "invalid_page"
			break
		}
		current := c.pages(ctx, vectorFilesFamily, id, &remaining)
		result.Pages += current.Pages
		result.Items = append(result.Items, current.Items...)
		parents = append(parents, vectorParentResult{
			ID: id, Complete: current.Complete, Status: current.Status,
			Pages: current.Pages, Items: len(current.Items), HTTPStatus: current.HTTPStatus,
		})
		unattempted--
		if !current.Complete {
			result.Complete = false
			if current.Status == "cancelled" || current.Status == "limit_reached" {
				result.Status = current.Status
				break
			}
			if result.Status == "complete" {
				result.Status = "incomplete"
			}
		}
	}
	if ctx.Err() != nil {
		result.Complete = false
		result.Status = "cancelled"
	}

	return result
}
