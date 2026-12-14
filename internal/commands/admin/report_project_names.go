package admin

import (
	"context"
	"os"
	"strings"
	"time"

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
	opts = append(opts, option.WithMaxRetries(0), option.WithMiddleware(checkAuditStatus))
	secrets := request.ConfiguredCredentials(cmd.Root(), os.LookupEnv)
	names := make(map[string]string)
	counts := make(map[string]int)
	_, gap := collectAuditIDs(ctx, auditResourceID, func(after string) (*pagination.ConversationCursorPage[openai.Project], error) {
		query := openai.AdminOrganizationProjectListParams{Limit: openai.Int(100), IncludeArchived: openai.Bool(true)}
		if after != "" {
			query.After = openai.String(after)
		}
		page, err := projects.List(ctx, query, opts...)
		if err != nil || page == nil {
			return page, err
		}
		fields := reportDirectoryFields(page.RawJSON(), "list", "data", "has_more", "last_id")
		more := fields["has_more"].Type
		if !fields["data"].IsArray() || (more != gjson.True && more != gjson.False) ||
			(page.HasMore && fields["last_id"].Type != gjson.String) {
			return nil, errIncompleteOrgLookup
		}
		return page, nil
	}, func(p openai.Project) (string, bool) {
		fields := reportDirectoryFields(p.RawJSON(), "organization.project", "id", "name")
		id, label := fields["id"], fields["name"]
		if id.Type != gjson.String || id.Str != p.ID ||
			(label.Type != gjson.Null && label.Type != gjson.String) {
			return p.ID, false
		}
		name := strings.TrimSpace(label.Str)
		if ids[p.ID] && projectSetupField(label.Str) && !containsConfiguredAdminCredential(name, secrets) {
			names[p.ID] = name
			counts[name]++
		}
		return p.ID, p.JSON.ID.Valid()
	})
	if gap != nil || ctx.Err() != nil {
		return nil
	}
	for id, name := range names {
		// A literal name like "Sales (proj_a)" can otherwise impersonate
		// the disambiguated label for a second project called "Sales".
		suffix := strings.LastIndex(name, " (")
		hasID := suffix >= 0 && strings.HasSuffix(name, ")") && ids[name[suffix+2:len(name)-1]]
		if counts[name] > 1 || ids[name] || hasID {
			names[id] = name + " (" + id + ")"
		}
	}
	return names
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
