package transform

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/tidwall/gjson"
)

// A project with no saved limit can still inherit an organization limit.
// Only an explicit null effective limit means expiration is optional.
func apiKeyExpiryPolicy(scope string) Transformer {
	keys := []string{"object", "max_expiry_seconds"}
	if scope == "project" {
		keys = append(keys, "effective_max_expiry_seconds")
	}
	return func(ctx context.Context, value gjson.Result) (gjson.Result, error) {
		fields, err := knownResourceFields(ctx, value, keys, nil)
		if err != nil || len(fields) != len(keys) || fields["object"].Str != scope+".api_key_expiry_policy" {
			return value, err
		}
		saved := fields["max_expiry_seconds"]
		limit := "None"
		if saved.Type != gjson.Null {
			limit = expiryInterval(saved)
			if limit == "" {
				return value, nil
			}
		}
		var summary struct {
			Organization string `json:"organization_limit,omitempty"`
			Expiration   string `json:"key_expiration,omitempty"`
			Interval     string `json:"maximum_interval,omitempty"`
			Source       string `json:"source,omitempty"`
			Project      string `json:"saved_project_limit,omitempty"`
		}
		effective := fields["effective_max_expiry_seconds"]
		switch {
		case scope == "organization":
			summary.Organization = limit
		case effective.Type == gjson.Null:
			if saved.Type != gjson.Null {
				return value, nil
			}
			summary.Expiration, summary.Project = "Optional", limit
		default:
			parts, err := knownResourceFields(ctx, effective, []string{"value", "source"}, nil)
			if err != nil {
				return value, err
			}
			summary.Interval = expiryInterval(parts["value"])
			summary.Source = parts["source"].Str
			if summary.Interval == "" || (summary.Source != "organization" && summary.Source != "project") {
				return value, nil
			}
			if summary.Source == "project" && parts["value"].Raw != saved.Raw {
				return value, nil
			}
			summary.Expiration, summary.Project = "Required", limit
		}
		data, err := json.Marshal(summary)
		return gjson.ParseBytes(data), err
	}
}

func expiryInterval(value gjson.Result) string {
	seconds, err := strconv.ParseInt(value.Raw, 10, 64)
	if err != nil || seconds < 1 {
		return ""
	}
	if seconds == 1 {
		return "1 second"
	}
	if seconds < 60 {
		return value.Raw + " seconds"
	}
	return formatDuration(seconds) + " (" + value.Raw + " seconds)"
}
