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
		return projects.List(ctx, query, opts...)
	}, func(p openai.Project) (string, bool) {
		if ids[p.ID] && p.JSON.Name.Valid() && projectSetupField(p.Name) && !containsConfiguredAdminCredential(p.Name, secrets) {
			name := strings.TrimSpace(p.Name)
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
