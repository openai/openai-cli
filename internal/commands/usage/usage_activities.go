package usage

import (
	"context"
	"maps"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
)

type usageActivity struct {
	request   func(*openai.AdminOrganizationUsageService, context.Context, ...option.RequestOption) error
	object    string
	groupings string
	metrics   []transform.UsageMetric
}

func (a usageActivity) supportsGroup(group string) bool {
	return strings.Contains(" "+a.groupings+" ", " "+group+" ")
}

var apiGroupings = map[string]string{
	"project": "project_id",
	"user":    "user_id",
	"api-key": "api_key_id",
	"model":   "model",
}

var activityNames = slices.Sorted(maps.Keys(activities))

// Generated service methods install the Admin API key security scheme.
// The report supplies the common query and raw body destination as options.
func usagePage[Params, Response any](method func(*openai.AdminOrganizationUsageService, context.Context, Params, ...option.RequestOption) (*Response, error)) func(*openai.AdminOrganizationUsageService, context.Context, ...option.RequestOption) error {
	return func(service *openai.AdminOrganizationUsageService, ctx context.Context, opts ...option.RequestOption) error {
		var params Params
		_, err := method(service, ctx, params, opts...)
		return err
	}
}

var activities = map[string]usageActivity{
	"completions": {
		request: usagePage((*openai.AdminOrganizationUsageService).Completions), object: "organization.usage.completions.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "input_tokens"}, {Name: "output_tokens"}, {Name: "num_model_requests"}},
	},
	"decisions": {
		request: usagePage((*openai.AdminOrganizationUsageService).Decisions), object: "organization.usage.decisions.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "input_tokens"}, {Name: "output_tokens"}, {Name: "num_model_requests"}},
	},
	"embeddings": {
		request: usagePage((*openai.AdminOrganizationUsageService).Embeddings), object: "organization.usage.embeddings.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "input_tokens"}, {Name: "num_model_requests"}},
	},
	"moderations": {
		request: usagePage((*openai.AdminOrganizationUsageService).Moderations), object: "organization.usage.moderations.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "input_tokens"}, {Name: "num_model_requests"}},
	},
	"images": {
		request: usagePage((*openai.AdminOrganizationUsageService).Images), object: "organization.usage.images.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "images"}, {Name: "num_model_requests"}},
	},
	"audio-speeches": {
		request: usagePage((*openai.AdminOrganizationUsageService).AudioSpeeches), object: "organization.usage.audio_speeches.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "characters"}, {Name: "num_model_requests"}},
	},
	"audio-transcriptions": {
		request: usagePage((*openai.AdminOrganizationUsageService).AudioTranscriptions), object: "organization.usage.audio_transcriptions.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "seconds"}, {Name: "num_model_requests"}},
	},
	"vector-stores": {
		request: usagePage((*openai.AdminOrganizationUsageService).VectorStores), object: "organization.usage.vector_stores.result", groupings: "project",
		metrics: []transform.UsageMetric{{Name: "max_daily_usage_bytes", Field: "usage_bytes", Maximum: true}},
	},
	"code-interpreter-sessions": {
		request: usagePage((*openai.AdminOrganizationUsageService).CodeInterpreterSessions), object: "organization.usage.code_interpreter_sessions.result", groupings: "project",
		metrics: []transform.UsageMetric{{Name: "num_sessions"}},
	},
	"file-search-calls": {
		request: usagePage((*openai.AdminOrganizationUsageService).FileSearchCalls), object: "organization.usage.file_searches.result", groupings: "project user api-key",
		metrics: []transform.UsageMetric{{Name: "num_requests"}},
	},
	"web-search-calls": {
		request: usagePage((*openai.AdminOrganizationUsageService).WebSearchCalls), object: "organization.usage.web_searches.result", groupings: "project user api-key model",
		metrics: []transform.UsageMetric{{Name: "num_requests"}, {Name: "num_model_requests"}},
	},
}
