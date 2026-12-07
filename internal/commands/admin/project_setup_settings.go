package admin

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	requestconfig "github.com/openai/openai-cli/internal/request"
	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type projectSetupSettings struct {
	RateLimits             map[string]map[string]int64 `json:"rate_limits,omitempty"`
	MonthlySpendLimitCents *int64                      `json:"monthly_spend_limit_cents,omitempty"`
	ModelPermissionMode    string                      `json:"model_permission_mode,omitempty"`
	ModelIDs               []string                    `json:"model_ids,omitempty"`
	HostedTools            map[string]bool             `json:"hosted_tools,omitempty"`
}

func parseProjectSetupSettings(cmd *cli.Command) (*projectSetupSettings, error) {
	invalid := func(msg string) (*projectSetupSettings, error) { return nil, &SetupError{message: msg, code: 3} }
	s := &projectSetupSettings{}
	var err error
	s.RateLimits, err = parseSetupRateLimits(cmd)
	if err != nil {
		return nil, err
	}
	if cmd.IsSet("monthly-spend-limit-cents") {
		cents := cmd.Int64("monthly-spend-limit-cents")
		if cents < 1 {
			return invalid("Supply a positive monthly spend limit in USD cents.")
		}
		s.MonthlySpendLimitCents = &cents
	}
	if cmd.IsSet("model-permission-mode") || cmd.IsSet("model-id") {
		s.ModelPermissionMode = cmd.String("model-permission-mode")
		s.ModelIDs = slices.Clone(cmd.StringSlice("model-id"))
		if (s.ModelPermissionMode != "allow_list" && s.ModelPermissionMode != "deny_list") || len(s.ModelIDs) == 0 {
			return invalid("Supply --model-permission-mode allow_list or deny_list and at least one --model-id.")
		}
		slices.Sort(s.ModelIDs)
		for i, id := range s.ModelIDs {
			if !projectSetupField(id) || strings.TrimSpace(id) != id || containsAdminCredential(cmd, id) || strings.HasPrefix(id, "sk-") || (i > 0 && s.ModelIDs[i-1] == id) {
				return invalid("Supply distinct model IDs on a single line.")
			}
		}
	}
	for _, f := range []string{"enable-tool", "disable-tool"} {
		for _, tool := range cmd.StringSlice(f) {
			switch tool {
			case "code_interpreter", "file_search", "image_generation", "mcp", "web_search":
			default:
				return invalid("Choose code_interpreter, file_search, image_generation, mcp, or web_search.")
			}
			if _, found := s.HostedTools[tool]; found {
				return invalid("Specify each hosted tool once.")
			}
			if s.HostedTools == nil {
				s.HostedTools = map[string]bool{}
			}
			s.HostedTools[tool] = f == "enable-tool"
		}
	}
	if s.MonthlySpendLimitCents == nil && s.ModelPermissionMode == "" && len(s.HostedTools) == 0 && len(s.RateLimits) == 0 {
		return nil, nil
	}
	return s, nil
}

func (s *projectSetupSettings) lines() []string {
	if s == nil {
		return nil
	}
	var lines []string
	if s.MonthlySpendLimitCents != nil {
		lines = append(lines, fmt.Sprintf("Monthly hard spend limit (USD cents): %d", *s.MonthlySpendLimitCents))
	}
	if s.ModelPermissionMode != "" {
		lines = append(lines, fmt.Sprintf("Model policy (full replacement): %s [%s]", s.ModelPermissionMode, strings.Join(s.ModelIDs, ", ")))
	}
	for _, model := range slices.Sorted(maps.Keys(s.RateLimits)) {
		for _, field := range slices.Sorted(maps.Keys(s.RateLimits[model])) {
			lines = append(lines, fmt.Sprintf("Rate limit %s %s: %d", model, field, s.RateLimits[model][field]))
		}
	}
	for _, tool := range slices.Sorted(maps.Keys(s.HostedTools)) {
		lines = append(lines, fmt.Sprintf("Hosted tool %s enabled: %t", tool, s.HostedTools[tool]))
	}
	return lines
}

// Resume compares the current setting before writing. Each update receives an independent readback.
func applyProjectSetting[T any](r *projectSetupRun, name string, get func(context.Context, string, ...option.RequestOption) (*T, error),
	update func(...option.RequestOption) error, matches func(*T) bool) error {
	var resp *http.Response
	if r.input.ProjectID != "" {
		current, err := get(r.ctx, r.result.ProjectID, option.WithResponseInto(&resp))
		if err == nil && projectSetupHTTPSuccess(resp) && current != nil {
			if matches(current) {
				return nil
			}
		} else if resp == nil || resp.StatusCode != http.StatusNotFound {
			return r.failure(resp, "Could not read the current "+name+".")
		}
	}
	resp = nil
	err := update(option.WithResponseInto(&resp), option.WithMiddleware(requestconfig.WithoutBodyReplay))
	if err != nil || !projectSetupHTTPSuccess(resp) {
		return r.failure(resp, "Could not confirm the update to "+name+".")
	}
	resp = nil
	current, err := get(r.ctx, r.result.ProjectID, option.WithResponseInto(&resp))
	if err != nil || !projectSetupHTTPSuccess(resp) || current == nil || !matches(current) {
		return r.failure(resp, "Could not verify "+name+".")
	}
	return nil
}

func (r *projectSetupRun) applySettings() error {
	s := r.input.Settings
	if s == nil {
		return nil
	}
	if err := r.applyRateLimits(s.RateLimits); err != nil {
		return err
	}
	projects := r.org.Projects
	id := r.result.ProjectID
	if s.MonthlySpendLimitCents != nil {
		params := openai.AdminOrganizationProjectSpendLimitUpdateParams{ThresholdAmount: *s.MonthlySpendLimitCents, Currency: "USD", Interval: "month"}
		err := applyProjectSetting(r, "monthly spend limit", projects.SpendLimit.Get, func(opts ...option.RequestOption) error {
			_, err := projects.SpendLimit.Update(r.ctx, id, params, opts...)
			return err
		}, func(v *openai.ProjectSpendLimit) bool {
			return v.Object == "project.spend_limit" && v.JSON.ThresholdAmount.Valid() && v.ThresholdAmount == params.ThresholdAmount && v.Currency == "USD" && v.Interval == "month"
		})
		if err != nil {
			return err
		}
	}
	if s.ModelPermissionMode != "" {
		params := openai.AdminOrganizationProjectModelPermissionUpdateParams{Mode: openai.AdminOrganizationProjectModelPermissionUpdateParamsMode(s.ModelPermissionMode), ModelIDs: s.ModelIDs}
		err := applyProjectSetting(r, "model permissions", projects.ModelPermissions.Get, func(opts ...option.RequestOption) error {
			_, err := projects.ModelPermissions.Update(r.ctx, id, params, opts...)
			return err
		}, func(v *openai.ProjectModelPermissions) bool {
			got := slices.Clone(v.ModelIDs)
			slices.Sort(got)
			return v.Object == "project.model_permissions" && string(v.Mode) == s.ModelPermissionMode && v.JSON.ModelIDs.Valid() && slices.Equal(got, s.ModelIDs)
		})
		if err != nil {
			return err
		}
	}
	if len(s.HostedTools) > 0 {
		err := applyProjectSetting(r, "hosted tool permissions", projects.HostedToolPermissions.Get, func(opts ...option.RequestOption) error {
			// A selected false value must reach the API. Omit all unselected tools.
			for tool, enabled := range s.HostedTools {
				opts = append(opts, option.WithJSONSet(tool+".enabled", enabled))
			}
			_, err := projects.HostedToolPermissions.Update(r.ctx, id, openai.AdminOrganizationProjectHostedToolPermissionUpdateParams{}, opts...)
			return err
		}, func(v *openai.ProjectHostedToolPermissions) bool {
			tools := gjson.Parse(v.RawJSON())
			for tool, enabled := range s.HostedTools {
				value := tools.Get(tool + ".enabled")
				if (value.Type != gjson.True && value.Type != gjson.False) || value.Bool() != enabled {
					return false
				}
			}
			return true
		})
		if err != nil {
			return err
		}
	}
	r.result.Settings = s
	return nil
}
