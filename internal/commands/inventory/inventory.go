// Package inventory owns read-only, explicitly projected project inventory reports.
// It does not reuse ordinary list output: those output contracts retain raw fields.
package inventory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/openai/openai-cli/internal/request"
)

type family struct {
	name, path, object, id              string
	admin, single, presenceOnly         bool
	projectPath, nextCursor, pageCursor bool
	bools                               []string
	numbers                             []string
	enums                               map[string]string
	tokens                              []string
}

// ProjectListResponse.data and the individual GET share the Project schema.
var projectFamily = family{name: "project", object: "organization.project", id: "id", admin: true, single: true, numbers: []string{"created_at", "archived_at"}, enums: map[string]string{"status": "active archived"}}

// These are reviewed GET operations from api_reference/openapi.transformed.yml.
// Never discover endpoints, fields, or continuation URLs from response data.
var families = []family{
	projectFamily,
	{name: "files", path: "files", object: "file", id: "id", numbers: []string{"created_at", "expires_at", "bytes"}, enums: map[string]string{"purpose": "assistants assistants_output batch batch_output fine-tune fine-tune-results vision user_data evals"}},
	{name: "vector_stores", path: "vector_stores", object: "vector_store", id: "id", numbers: []string{"created_at", "expires_at", "last_active_at", "usage_bytes"}, enums: map[string]string{"status": "expired in_progress completed"}},
	{name: "users", path: "users", object: "organization.project.user", id: "id", admin: true, numbers: []string{"added_at"}, enums: map[string]string{"role": "owner member"}},
	{name: "groups", path: "groups", object: "project.group", id: "group_id", admin: true, nextCursor: true, numbers: []string{"created_at"}, enums: map[string]string{"group_type": "group tenant_group"}},
	{name: "service_accounts", path: "service_accounts", object: "organization.project.service_account", id: "id", admin: true, numbers: []string{"created_at"}, enums: map[string]string{"role": "owner member none"}},
	{name: "api_keys", path: "api_keys", object: "organization.project.api_key", id: "id", admin: true, numbers: []string{"created_at", "expires_at", "last_used_at"}, enums: map[string]string{"owner_project_access": "active inactive"}},
	{name: "certificates", path: "certificates", object: "organization.project.certificate", id: "id", admin: true, numbers: []string{"created_at"}, bools: []string{"active"}},
	{name: "roles", path: "roles", object: "role", id: "id", admin: true, projectPath: true, nextCursor: true, bools: []string{"predefined_role"}},
	{name: "hosted_tools", path: "hosted_tool_permissions", admin: true, single: true},
	{name: "model_permissions", path: "model_permissions", admin: true, single: true},
	{name: "data_retention", path: "data_retention", admin: true, single: true},
	{name: "spend_limit", path: "spend_limit", admin: true, single: true},
	{name: "spend_alerts", path: "spend_alerts", object: "project.spend_alert", id: "id", admin: true},
	{name: "health_alert_rules", path: "health/alert_rules", object: "health.alert_rule", id: "id", admin: true, nextCursor: true, pageCursor: true, bools: []string{"enabled"}, numbers: []string{"version", "created_at", "updated_at"}},
	{name: "rate_limits", path: "rate_limits", object: "project.rate_limit", id: "id", admin: true, tokens: []string{"model"}, numbers: []string{"max_requests_per_1_minute", "max_tokens_per_1_minute", "max_images_per_1_minute", "max_audio_megabytes_per_1_minute", "max_requests_per_1_day", "batch_1_day_max_input_tokens"}},
}

var hostedTools = []string{"file_search", "web_search", "image_generation", "mcp", "code_interpreter"}

type scope struct {
	ProjectID           string `json:"project_id"`
	ProjectContext      string `json:"project_context"`
	OrganizationContext string `json:"organization_context"`
	Visibility          string `json:"visibility"`
}

type report struct {
	SchemaVersion int            `json:"schema_version"`
	Scope         scope          `json:"scope"`
	Filters       []string       `json:"families_requested"`
	KeyFilter     string         `json:"api_key_owner_project_access"`
	Complete      bool           `json:"complete"`
	Families      []familyResult `json:"families"`
	Omitted       []string       `json:"omitted_families"`
	Redaction     string         `json:"redaction"`
}

type familyResult struct {
	Name               string                 `json:"name"`
	Selected           bool                   `json:"selected"`
	Complete           bool                   `json:"complete"`
	Status             string                 `json:"status"`
	Pages              int                    `json:"pages"`
	Items              []map[string]any       `json:"items"`
	HTTPStatus         int                    `json:"http_status,omitempty"`
	Dependency         bool                   `json:"dependency,omitempty"`
	ParentDiscovery    *vectorParentDiscovery `json:"parent_discovery,omitempty"`
	Parents            *[]vectorParentResult  `json:"parents,omitempty"`
	UnattemptedParents *int                   `json:"unattempted_parents,omitempty"`
}

const (
	pageReadTimeout   = 60 * time.Second
	maxPagesPerFamily = 1000
	maxTotalItems     = 100000
)

var errLimit = errors.New("inventory limit reached")

type readPage func(context.Context, family, string, url.Values) (*http.Response, error)

type projectedPage struct {
	items  []map[string]any
	more   bool
	cursor string
}

// Keep the deadline active until the body has been decoded and closed.
func (c *collector) readWithin(ctx context.Context, timeout time.Duration, f family, owner, path string, query url.Values) (projectedPage, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	response, err := c.read(ctx, f, path, query)
	var page projectedPage
	status := 0
	if response != nil {
		status = response.StatusCode
		if response.Body != nil {
			defer response.Body.Close()
		}
	}
	if err == nil && status == http.StatusOK {
		if response.Body == nil {
			return page, status, errInvalid
		}
		if f.presenceOnly {
			ids := response.Header.Values("OpenAI-Project")
			if len(ids) > 1 || len(ids) == 1 && ids[0] != owner {
				return page, status, errInvalid
			}
		}
		body := &pageReader{ctx: ctx, source: response.Body}
		page.items, page.more, page.cursor, err = decodePage(body, f, owner, c.secrets, maxTotalItems-c.usedItems)
		if body.err != nil {
			err = body.err
		}
	}
	if ctx.Err() != nil {
		return projectedPage{}, 0, ctx.Err()
	}
	return page, status, err
}

func collectInventory(ctx context.Context, target scope, selected []string, secrets []string, read readPage, listedProject map[string]any) report {
	r := report{SchemaVersion: 1, Scope: target, Filters: selected, KeyFilter: "any", Complete: true,
		Families: []familyResult{}, Omitted: []string{"batches (organization listing scope not verified)", "responses", "conversations", "chat_completions", "assistants_threads", "evals", "fine_tuning", "uploads", "webhooks", "skills", "audio", "models", "vector_store_files", "file_contents", "role_permissions_and_inherited_access", "other_spend_limits", "other_hosted_tools", "organization_resources", "other_unlisted_families"},
		Redaction: "allowlisted_metadata_only; names, filenames, emails, contents, metadata, key values (including redacted_value), and unknown fields omitted; financial policy and security posture may be retained and are sensitive; identifiers retained"}
	c := collector{read: read, secrets: secrets}
	childSelected := slices.Contains(selected, vectorFilesFamily.name)
	var vectorParent familyResult
	for _, f := range families {
		requested := slices.Contains(selected, f.name)
		discover := childSelected && f.name == "vector_stores"
		if !requested && !discover {
			r.Families = append(r.Families, familyResult{Name: f.name, Status: "not_selected", Items: []map[string]any{}})
			continue
		}
		var result familyResult
		if f.name == "project" && listedProject != nil {
			// This record came from one validated organization list page.
			// Count it against the report budget without issuing a second GET.
			result = familyResult{Name: f.name, Selected: true, Complete: true, Status: "complete", Pages: 1, Items: []map[string]any{listedProject}}
			c.usedItems++
		} else {
			remaining := maxPagesPerFamily
			result = c.pages(ctx, f, target.ProjectID, &remaining)
		}
		if discover {
			result.Dependency = !requested
			vectorParent = result
		}
		r.Complete = r.Complete && result.Complete
		r.Families = append(r.Families, result)
	}
	if childSelected {
		child := c.vectorFiles(ctx, vectorParent)
		r.Complete = r.Complete && child.Complete
		r.Families = append(r.Families, child)
		r.Omitted = slices.DeleteFunc(r.Omitted, func(name string) bool { return name == vectorFilesFamily.name })
	}
	return r
}

// A report shares its item limit across all reads, including child pages.
type collector struct {
	read      readPage
	secrets   []string
	usedItems int
}

func (c *collector) full() bool {
	return c.usedItems >= maxTotalItems
}

// Each root resource gets its own request allowance. All stores share one
// allowance for file reads, including failed attempts. Cursors stay local.
func (c *collector) pages(ctx context.Context, f family, owner string, remaining *int) familyResult {
	result := familyResult{Name: f.name, Selected: true, Items: []map[string]any{}}
	path := f.path
	switch {
	case f.name == vectorFilesFamily.name:
		// URL resolution normalizes dot segments even after PathEscape.
		if owner == "." || owner == ".." {
			result.Status = "invalid_page"
			return result
		}
		path = "vector_stores/" + url.PathEscape(owner) + "/files"
	case f.name == "projects":
		path = "organization/projects"
	case f.projectPath:
		path = "projects/" + url.PathEscape(owner) + "/" + f.path
	case f.admin:
		path = "organization/projects/" + url.PathEscape(owner)
		if f.path != "" {
			path += "/" + f.path
		}
	}

	seen, cursors := map[string]bool{}, map[string]bool{}
	after := ""
	for {
		if ctx.Err() != nil {
			result.Status = "cancelled"
			break
		}
		if *remaining == 0 || c.full() {
			result.Status = "limit_reached"
			break
		}
		query := url.Values{}
		if !f.single {
			query.Set("limit", "100")
		}
		if after != "" {
			if f.pageCursor {
				query.Set("page", after)
			} else {
				query.Set("after", after)
			}
		}
		if f.name == "projects" {
			query.Set("include_archived", "true")
		}
		if f.name == "api_keys" {
			query.Set("owner_project_access", "any")
		}
		*remaining--
		page, status, err := c.readWithin(ctx, pageReadTimeout, f, owner, path, query)
		if ctx.Err() != nil {
			result.Status = "cancelled"
			break
		}
		if errors.Is(err, context.DeadlineExceeded) {
			result.Status = "timed_out"
			break
		}
		if errors.Is(err, errLimit) {
			result.Status = "limit_reached"
			break
		}
		if status == http.StatusOK && errors.Is(err, errInvalid) {
			result.Status = "invalid_page"
			break
		}
		if err != nil || status != 200 {
			result.Status = "request_failed"
			if status == 401 || status == 403 {
				result.Status = "permission_denied"
			}
			if status >= 100 && status <= 599 {
				result.HTTPStatus = status
			}
			break
		}
		items, more, cursor := page.items, page.more, page.cursor
		if (more && cursors[cursor]) || (f.id == "" && !f.single) {
			result.Status = "invalid_page"
			break
		}
		if f.id != "" {
			for _, item := range items {
				id := item[f.id].(string)
				if seen[id] {
					result.Status = "invalid_page"
					return result
				}
				seen[id] = true
			}
		}
		c.usedItems += len(items)
		result.Pages++
		result.Items = append(result.Items, items...)
		if !more {
			result.Complete = true
			result.Status = "complete"
			break
		}
		cursors[cursor] = true
		after = cursor
	}
	return result
}

var errInvalid = errors.New("invalid inventory page")

func safeToken(value string, secrets []string) bool {
	if value == "" || request.ContainsCredential(value, secrets) {
		return false
	}
	for _, c := range value {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.' || c == ':') {
			return false
		}
	}
	return true
}

// Opaque cursors are returned only as an encoded query to the reviewed endpoint.
func safeOpaqueCursor(value string, secrets []string, maxLen int) bool {
	if len(value) == 0 || len(value) > maxLen || !utf8.ValidString(value) || request.ContainsCredential(value, secrets) {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func stringField(raw json.RawMessage) (string, bool) {
	var value string
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

// encoding/json replaces unpaired surrogates with U+FFFD. Check the original
// escapes only when decoding could have introduced a replacement character.
func losslessCursor(raw json.RawMessage, decoded string) bool {
	if !strings.ContainsRune(decoded, utf8.RuneError) {
		return true
	}
	// stringField checked JSON syntax. Keep bounds checks local to the scanner.
	for len(raw) > 0 {
		if raw[0] != '\\' {
			raw = raw[1:]
			continue
		}
		if len(raw) < 2 {
			return false
		}
		if raw[1] != 'u' {
			raw = raw[2:] // Skip the entire escape, including escaped backslashes.
			continue
		}
		if len(raw) < 6 {
			return false
		}
		first, _ := strconv.ParseUint(string(raw[2:6]), 16, 16)
		raw = raw[6:]
		if !utf16.IsSurrogate(rune(first)) {
			continue
		}
		if len(raw) < 6 || string(raw[:2]) != `\u` {
			return false
		}
		second, _ := strconv.ParseUint(string(raw[2:6]), 16, 16)
		if utf16.DecodeRune(rune(first), rune(second)) == utf8.RuneError {
			return false
		}
		raw = raw[6:]
	}
	return true
}

func decodePage(body io.Reader, f family, project string, secrets []string, remaining int) ([]map[string]any, bool, string, error) {
	if f.presenceOnly {
		remaining = min(1, remaining)
	}
	envelope, items, err := decodeEnvelope(body, f, project, secrets, remaining)
	if err != nil {
		return nil, false, "", err
	}
	if f.name == "spend_limit" {
		object, ok := stringField(envelope["object"])
		if !ok || object != "project.spend_limit" {
			return nil, false, "", errInvalid
		}
		amount, err := strconv.ParseInt(strings.TrimSpace(string(envelope["threshold_amount"])), 10, 64)
		if err != nil {
			return nil, false, "", errInvalid
		}
		currency, ok := stringField(envelope["currency"])
		if !ok || currency != "USD" {
			return nil, false, "", errInvalid
		}
		interval, ok := stringField(envelope["interval"])
		if !ok || interval != "month" {
			return nil, false, "", errInvalid
		}
		raw, err := nestedSetting(envelope["enforcement"], "status")
		if err != nil {
			return nil, false, "", errInvalid
		}
		status, ok := stringField(raw)
		if !ok || (status != "inactive" && status != "enforcing") {
			return nil, false, "", errInvalid
		}
		return []map[string]any{{"object": object, "threshold_amount": amount, "currency": currency, "interval": interval, "enforcement": map[string]any{"status": status}}}, false, "", nil
	}

	if f.name == "data_retention" {
		object, ok := stringField(envelope["object"])
		if !ok || object != "project.data_retention" {
			return nil, false, "", errInvalid
		}
		kind, ok := stringField(envelope["type"])
		if !ok {
			return nil, false, "", errInvalid
		}
		switch kind {
		case "organization_default", "none", "zero_data_retention", "modified_abuse_monitoring", "enhanced_zero_data_retention", "enhanced_modified_abuse_monitoring":
			return []map[string]any{{"object": object, "type": kind}}, false, "", nil
		default:
			return nil, false, "", errInvalid
		}
	}
	if f.name == "model_permissions" {
		object, ok := stringField(envelope["object"])
		if !ok || object != "project.model_permissions" {
			return nil, false, "", errInvalid
		}
		mode, ok := stringField(envelope["mode"])
		if !ok || (mode != "allow_list" && mode != "deny_list") {
			return nil, false, "", errInvalid
		}
		var ids []string
		if json.Unmarshal(envelope["model_ids"], &ids) != nil || ids == nil {
			return nil, false, "", errInvalid
		}
		if len(ids) > maxTotalItems {
			return nil, false, "", errLimit
		}
		for _, id := range ids {
			if !safeToken(id, secrets) {
				return nil, false, "", errInvalid
			}
		}
		return []map[string]any{{"object": object, "mode": mode, "model_ids": ids}}, false, "", nil
	}
	// The singleton has no API ID; expose only five named boolean settings.
	if f.name == "hosted_tools" {
		item := map[string]any{}
		for _, name := range hostedTools {
			raw, err := nestedSetting(envelope[name], "enabled")
			if err != nil {
				return nil, false, "", errInvalid
			}
			enabled := string(raw)
			if enabled != "true" && enabled != "false" {
				return nil, false, "", errInvalid
			}
			item[name] = map[string]any{"enabled": enabled == "true"}
		}
		return []map[string]any{item}, false, "", nil
	}
	if f.single {
		item, err := projectRecord(envelope, f, project, secrets)
		if err != nil {
			return nil, false, "", err
		}
		return []map[string]any{item}, false, "", nil
	}
	if f.presenceOnly && !validStorageEnvelope(envelope, items, project) {
		return nil, false, "", errInvalid
	}
	expectedObject := "list"
	if f.pageCursor {
		expectedObject = "page"
	}
	object, _ := stringField(envelope["object"])
	if object != expectedObject || items == nil || (string(envelope["has_more"]) != "true" && string(envelope["has_more"]) != "false") {
		return nil, false, "", errInvalid
	}
	more := string(envelope["has_more"]) == "true"
	last := ""
	if len(items) != 0 {
		last = items[len(items)-1][f.id].(string)
	}
	if f.nextCursor {
		if more {
			cursor, ok := stringField(envelope["next"])
			limit := 4096
			if f.pageCursor {
				limit = 8192
			}
			validCursor := safeOpaqueCursor(cursor, secrets, limit)
			// Groups previously accepted ID-shaped cursors up to the page budget.
			// Keep those working beyond the opaque cursor limit.
			if f.name == "groups" && len(cursor) > limit {
				validCursor = safeToken(cursor, secrets)
			}
			if !ok || !validCursor {
				return nil, false, "", errInvalid
			}
			if !losslessCursor(envelope["next"], cursor) {
				return nil, false, "", errInvalid
			}
			return items, more, cursor, nil
		}
		if string(envelope["next"]) != "null" {
			return nil, false, "", errInvalid
		}
	}
	if more {
		if len(items) == 0 {
			return nil, false, "", errInvalid
		}
		// Admin cursor schemas allow omitted/null last_id; after is the last record ID.
		if raw, exists := envelope["last_id"]; exists && string(raw) != "null" {
			cursor, ok := stringField(raw)
			if !ok || cursor != last {
				return nil, false, "", errInvalid
			}
		} else if !f.admin {
			return nil, false, "", errInvalid
		}
	}
	return items, more, last, nil
}

func projectRecord(source map[string]json.RawMessage, f family, project string, secrets []string) (map[string]any, error) {
	id, ok := stringField(source[f.id])
	object, _ := stringField(source["object"])
	if !ok || !safeToken(id, secrets) || object != f.object {
		return nil, errInvalid
	}
	if f.presenceOnly && !storageProjectMatches(source, project) {
		return nil, errInvalid
	}
	if f.single && id != project || f.name == "projects" && !validProject(id, secrets) {
		return nil, errInvalid
	}
	if f.name == "groups" {
		value, _ := stringField(source["project_id"])
		if value != project {
			return nil, errInvalid
		}
	}
	if f.name == "vector_store_files" {
		value, ok := stringField(source["vector_store_id"])
		if !ok || value != project || !safeToken(value, secrets) {
			return nil, errInvalid
		}
		for _, key := range []string{"usage_bytes", "created_at", "status"} {
			if value, ok := source[key]; !ok || string(value) == "null" {
				return nil, errInvalid
			}
		}
	}

	item := map[string]any{f.id: id, "object": f.object}
	if f.name == "spend_alerts" {
		amount, err := strconv.ParseInt(string(source["threshold_amount"]), 10, 64)
		currency, currencyOK := stringField(source["currency"])
		interval, intervalOK := stringField(source["interval"])
		if err != nil || !currencyOK || currency != "USD" || !intervalOK || interval != "month" ||
			request.ContainsCredential(string(source["threshold_amount"]), secrets) ||
			request.ContainsCredential(currency, secrets) || request.ContainsCredential(interval, secrets) {
			return nil, errInvalid
		}
		item["threshold_amount"], item["currency"], item["interval"] = amount, currency, interval
	}

	for _, key := range f.numbers {
		value, exists := source[key]
		if !exists {
			continue
		}
		if string(value) == "null" {
			// Vector stores allow null expiration and activity times only.
			if f.name == "vector_stores" && (key == "usage_bytes" || key == "created_at") {
				return nil, errInvalid
			}
			item[key] = nil
			continue
		}
		n, err := strconv.ParseInt(string(value), 10, 64)
		if err != nil || n < 0 || request.ContainsCredential(string(value), secrets) {
			return nil, errInvalid
		}
		item[key] = n
	}
	for key, allowed := range f.enums {
		value, exists := source[key]
		if !exists {
			continue
		}
		// Project.status is nullable in the checked-in schema.
		if f.object == projectFamily.object && key == "status" && string(value) == "null" {
			item[key] = nil
			continue
		}
		s, ok := stringField(value)
		if !ok || !slices.Contains(strings.Fields(allowed), s) || request.ContainsCredential(s, secrets) {
			return nil, errInvalid
		}
		item[key] = s
	}
	for _, key := range f.tokens {
		value, exists := source[key]
		if !exists {
			continue
		}
		s, ok := stringField(value)
		if !ok || !safeToken(s, secrets) {
			return nil, errInvalid
		}
		item[key] = s
	}
	for _, key := range f.bools {
		value, exists := source[key]
		if !exists {
			continue
		}
		switch string(value) {
		case "true":
			item[key] = true
		case "false":
			item[key] = false
		default:
			return nil, errInvalid
		}
	}
	return item, nil
}
