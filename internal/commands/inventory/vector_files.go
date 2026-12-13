package inventory

import (
	"context"
	"errors"
	"net/url"
)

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

func collectVectorFiles(ctx context.Context, parent familyResult, secrets []string, read readPage, usedBytes, usedItems *int) familyResult {
	parents := []vectorParentResult{}
	unattempted := len(parent.Items)
	result := familyResult{Name: vectorFilesFamily.name, Selected: true, Status: "parent_discovery_incomplete", Items: []map[string]any{}, ParentDiscovery: &vectorParentDiscovery{Complete: parent.Complete, Status: parent.Status, Pages: parent.Pages}, Parents: &parents, UnattemptedParents: &unattempted}
	if parent.Complete {
		result.Complete = true
		result.Status = "complete"
	}
	attempts := 0
	for _, item := range parent.Items {
		if ctx.Err() != nil {
			result.Complete = false
			result.Status = "cancelled"
			break
		}
		if attempts >= maxVectorFileReadAttempts || *usedBytes >= maxTotalPageBytes || *usedItems >= maxTotalItems {
			result.Complete = false
			result.Status = "limit_reached"
			break
		}
		id, ok := item["id"].(string)
		if !ok || !safeToken(id, secrets) {
			result.Complete = false
			result.Status = "invalid_page"
			break
		}
		current := vectorParentResult{ID: id, Status: "incomplete"}
		seen, cursors := map[string]bool{}, map[string]bool{}
		after := ""
		for {
			if ctx.Err() != nil {
				current.Status = "cancelled"
				break
			}
			if attempts >= maxVectorFileReadAttempts || *usedBytes >= maxTotalPageBytes || *usedItems >= maxTotalItems {
				current.Status = "limit_reached"
				break
			}
			// Dot segments are normalized during URL resolution, even after PathEscape.
			if id == "." || id == ".." {
				current.Status = "invalid_page"
				break
			}
			query := url.Values{"limit": []string{"100"}}
			if after != "" {
				query.Set("after", after)
			}
			attempts++
			path := "vector_stores/" + url.PathEscape(id) + "/files"
			body, status, err := readWithin(ctx, pageReadTimeout, vectorFilesFamily, path, query, read)

			if ctx.Err() != nil {
				current.Status = "cancelled"
				break
			}
			if errors.Is(err, context.DeadlineExceeded) {
				current.Status = "timed_out"
				break
			}
			if errors.Is(err, errLimit) || len(body) > maxPageBytes || len(body) > maxTotalPageBytes-*usedBytes {
				current.Status = "limit_reached"
				break
			}
			*usedBytes += len(body)
			if err != nil || status != 200 {
				current.Status = "request_failed"
				if status == 401 || status == 403 {
					current.Status = "permission_denied"
				}
				if status >= 100 && status <= 599 {
					current.HTTPStatus = status
				}
				break
			}
			items, more, cursor, err := projectPage(body, vectorFilesFamily, id, secrets)
			if err != nil {
				current.Status = "invalid_page"
				if errors.Is(err, errLimit) {
					current.Status = "limit_reached"
				}
				break
			}
			if len(items) > maxTotalItems-*usedItems {
				current.Status = "limit_reached"
				break
			}
			duplicate := false
			for _, item := range items {
				if seen[item["id"].(string)] {
					duplicate = true
				}
			}
			if duplicate || (more && cursors[cursor]) {
				current.Status = "invalid_page"
				break
			}
			for _, item := range items {
				seen[item["id"].(string)] = true
			}
			cursors[cursor] = true
			*usedItems += len(items)
			current.Pages++
			current.Items += len(items)
			result.Pages++
			result.Items = append(result.Items, items...)
			if !more {
				current.Complete = true
				current.Status = "complete"
				break
			}
			after = cursor
		}
		parents = append(parents, current)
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
