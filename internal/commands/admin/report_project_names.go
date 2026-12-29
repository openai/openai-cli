package admin

import (
	"context"
	"encoding/json"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/pagination"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

// ReportProjectNames labels only the projects already in a terminal report.
// An optional lookup must not lose a valid report or silently join two projects.
func ReportProjectNames(ctx context.Context, cmd *cli.Command, projects openai.AdminOrganizationProjectService, opts []option.RequestOption, ids map[string]bool) map[string]string {
	if len(ids) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	opts = append(opts[:len(opts):len(opts)], option.WithMaxRetries(0), option.WithMiddleware(checkAuditStatus))
	secrets := request.ConfiguredCredentials(cmd.Root(), os.LookupEnv)
	names := make(map[string]string)
	counts := make(map[string]int)
	listed, gap := collectAuditIDs(ctx, "", auditResourceID, func(after string) (*pagination.ConversationCursorPage[openai.Project], error) {
		query := openai.AdminOrganizationProjectListParams{Limit: openai.Int(100), IncludeArchived: openai.Bool(true)}
		if after != "" {
			query.After = openai.String(after)
		}
		// The SDK decoder accepts the first JSON value from a concatenated
		// response. Require a single page and preserve the SDK's media types.
		var raw []byte
		var response *http.Response
		pageOptions := append(opts, option.WithResponseBodyInto(&raw), option.WithResponseInto(&response))
		if _, err := projects.List(ctx, query, pageOptions...); err != nil {
			return nil, err
		}
		if response == nil || ctx.Err() != nil {
			return nil, errIncompleteOrgLookup
		}
		media, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		if !strings.Contains(media, "application/json") && !strings.HasSuffix(media, "+json") {
			return nil, errIncompleteOrgLookup
		}
		var page pagination.ConversationCursorPage[openai.Project]
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, err
		}
		fields := reportDirectoryFields(page.RawJSON(), "list", "data", "has_more", "last_id")
		more := fields["has_more"].Type
		if !fields["data"].IsArray() || (more != gjson.True && more != gjson.False) ||
			(page.HasMore && fields["last_id"].Type != gjson.String) {
			return nil, errIncompleteOrgLookup
		}
		return &page, nil
	}, func(p openai.Project) (string, bool) {
		fields := reportDirectoryFields(p.RawJSON(), "organization.project", "id", "name")
		id, label := fields["id"], fields["name"]
		if id.Type != gjson.String || id.Str != p.ID ||
			(label.Type != gjson.Null && label.Type != gjson.String) {
			return p.ID, false
		}
		name := strings.TrimSpace(label.Str)
		key := reportProjectNameKey(name)
		if key != "" && projectSetupField(label.Str) && !containsConfiguredAdminCredential(name, secrets) {
			// A namesake may be archived or have no activity in this period.
			counts[key]++
			if ids[p.ID] {
				names[p.ID] = name
			}
		}
		return p.ID, p.JSON.ID.Valid()
	})
	if gap != nil || ctx.Err() != nil {
		return nil
	}
	// A literal name can match an ID or a label used in another period.
	knownIDs := make(map[string]bool, len(listed))
	for id := range ids {
		knownIDs[reportProjectNameKey(id)] = true
	}
	for _, id := range listed {
		knownIDs[reportProjectNameKey(id)] = true
	}
	for id, name := range names {
		// A literal name like "Sales (proj_a)" can otherwise impersonate
		// the disambiguated label for a second project called "Sales".
		key := reportProjectNameKey(name)
		suffix := strings.LastIndex(key, " (")
		hasID := suffix >= 0 && strings.HasSuffix(key, ")") && knownIDs[key[suffix+2:len(key)-1]]
		if counts[key] > 1 || knownIDs[key] || hasID {
			names[id] = name + " (" + id + ")"
		}
	}
	return names
}

// Terminals can render printable marks such as U+034F and variation selectors
// invisibly. Ignore them for comparisons, keeping the original name for display.
func reportProjectNameKey(name string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Variation_Selector) {
			return -1
		}
		return r
	}, name))
}

// The SDK can coerce non-string names or choose one of two conflicting IDs.
// Check the original fields before replacing any report ID with a name.
func reportDirectoryFields(raw, object string, keys ...string) map[string]gjson.Result {
	keys = append(keys, "object", "error")
	fields := make(map[string]gjson.Result, len(keys))
	gjson.Parse(raw).ForEach(func(key, value gjson.Result) bool {
		for _, name := range keys {
			if strings.EqualFold(key.Str, name) {
				if _, duplicate := fields[name]; duplicate || key.Str != name {
					fields = nil
					return false
				}
				fields[name] = value
				break
			}
		}
		return true
	})
	if kind := fields["object"]; (kind.Exists() && kind.Str != object) || fields["error"].Type != gjson.Null {
		return nil
	}
	return fields
}
