package admin

import (
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

const setupRateLimitHelp = "For all rate-limit fields, run the same executable with help --all projects rate-limits update. Drop the leading -- and replace hyphens with underscores. Setup can change only fields the model reports as integers."

func parseSetupRateLimits(cmd *cli.Command) (map[string]map[string]int64, error) {
	var limits map[string]map[string]int64
	for _, entry := range cmd.StringSlice("rate-limit") {
		target, raw, ok := strings.Cut(entry, "=")
		i := strings.LastIndexByte(target, ':')
		if !ok || i < 1 || !projectSetupField(target) || containsAdminCredential(cmd, target) || strings.HasPrefix(strings.ToLower(target), "sk-") {
			return nil, &SetupError{message: "Use --rate-limit MODEL:FIELD=VALUE.", code: 3}
		}
		model, field := target[:i], target[i+1:]
		if strings.HasPrefix(model, "ft:") || strings.HasSuffix(model, "-shared") {
			return nil, &SetupError{message: "Fine-tuned and shared model rate limits are read-only in guided setup.", code: 3}
		}
		switch field {
		case "max_requests_per_1_minute", "max_tokens_per_1_minute", "max_images_per_1_minute", "max_audio_megabytes_per_1_minute", "max_requests_per_1_day", "max_tokens_per_1_day", "batch_1_day_max_input_tokens":
		default:
			return nil, &SetupError{message: setupRateLimitHelp, code: 3}
		}
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 || strings.TrimSpace(model) != model {
			return nil, &SetupError{message: "Supply a model and a nonnegative integer rate limit.", code: 3}
		}
		if _, duplicate := limits[model][field]; duplicate {
			return nil, &SetupError{message: "Specify each model rate-limit field once.", code: 3}
		}
		if limits == nil {
			limits = map[string]map[string]int64{}
		}
		if limits[model] == nil {
			limits[model] = map[string]int64{}
		}
		limits[model][field] = value
	}
	return limits, nil
}

func setupRateLimitMatches(row openai.ProjectRateLimit, field string, want int64) bool {
	value := gjson.Get(row.RawJSON(), field)
	if value.Type != gjson.Number {
		return false
	}
	got, err := strconv.ParseInt(value.Raw, 10, 64)
	return err == nil && got == want
}

func (r *projectSetupRun) validRateLimit(row openai.ProjectRateLimit) bool {
	return row.Object == "project.rate_limit" && auditString(row.JSON.ID) && validAccessID(r.cmd, row.ID) &&
		auditString(row.JSON.Model) && projectSetupField(row.Model) &&
		validSetupProjectScope(r.result.ProjectID, row.JSON.ExtraFields)
}

func (r *projectSetupRun) findRateLimits(targets map[string]map[string]int64) (map[string]openai.ProjectRateLimit, error) {
	q := openai.AdminOrganizationProjectRateLimitListRateLimitsParams{Limit: openai.Int(100)}
	result := map[string]openai.ProjectRateLimit{}
	seenCursors := map[string]bool{}
	seenIDs := map[string]bool{}
	for {
		var resp *http.Response
		page, err := r.org.Projects.RateLimits.ListRateLimits(r.ctx, r.result.ProjectID, q,
			option.WithResponseInto(&resp), option.WithMiddleware(checkProjectSetupResponse))
		if err != nil || resp == nil || resp.StatusCode != http.StatusOK || !validAuditCursorPage(r.result.ProjectID, page) {
			return nil, r.failure(resp, "Could not read all project rate limits.")
		}
		for _, row := range page.Data {
			if !r.validRateLimit(row) {
				return nil, r.failure(nil, "The API returned an incomplete rate-limit record.")
			}
			if seenIDs[row.ID] {
				return nil, r.failure(nil, "The rate-limit list returned a duplicate ID.")
			}
			seenIDs[row.ID] = true
			if _, wanted := targets[row.Model]; wanted {
				if _, duplicate := result[row.Model]; duplicate {
					return nil, r.failure(nil, "Multiple rate-limit records matched one requested model.")
				}
				for field := range targets[row.Model] {
					value := gjson.Get(row.RawJSON(), field)
					_, err := strconv.ParseInt(value.Raw, 10, 64)
					if value.Type != gjson.Number || err != nil {
						return nil, r.failure(nil, "The model did not report a numeric value for a requested rate-limit field.")
					}
				}
				result[row.Model] = row
			}
		}
		if !page.HasMore {
			break
		}
		if len(page.Data) == 0 || !auditString(page.JSON.LastID) || !projectSetupField(page.LastID) || seenCursors[page.LastID] {
			return nil, r.failure(nil, "Could not confirm the rate-limit list cursor.")
		}
		seenCursors[page.LastID] = true
		q.After = openai.String(page.LastID)
	}
	if len(targets) != len(result) {
		return nil, r.failure(nil, "The project has no rate-limit record for a requested model.")
	}
	return result, nil
}

func (r *projectSetupRun) applyRateLimits(targets map[string]map[string]int64) error {
	if len(targets) == 0 {
		return nil
	}
	before, err := r.findRateLimits(targets)
	if err != nil {
		return err
	}
	changed := false
	for _, model := range slices.Sorted(maps.Keys(targets)) {
		var opts []option.RequestOption
		for _, field := range slices.Sorted(maps.Keys(targets[model])) {
			if value := targets[model][field]; !setupRateLimitMatches(before[model], field, value) {
				opts = append(opts, option.WithJSONSet(field, value))
			}
		}
		if len(opts) == 0 {
			continue
		}
		var resp *http.Response
		opts = append(opts, option.WithResponseInto(&resp), option.WithMiddleware(requestconfig.WithoutBodyReplay),
			option.WithMiddleware(checkProjectSetupResponse))
		row, err := r.org.Projects.RateLimits.UpdateRateLimit(r.ctx, r.result.ProjectID, before[model].ID, openai.AdminOrganizationProjectRateLimitUpdateRateLimitParams{}, opts...)
		if err != nil || resp == nil || resp.StatusCode != http.StatusOK || row == nil ||
			!r.validRateLimit(*row) || row.ID != before[model].ID || row.Model != model {
			return r.failure(resp, "Could not confirm the model rate-limit update.")
		}
		changed = true
	}
	if !changed {
		return nil
	}
	after, err := r.findRateLimits(targets)
	if err != nil {
		return err
	}
	for model, fields := range targets {
		for field, value := range fields {
			if after[model].ID != before[model].ID || !setupRateLimitMatches(after[model], field, value) {
				return r.failure(nil, "Could not verify the model rate limit.")
			}
		}
	}
	return nil
}
