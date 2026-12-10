package auth

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"unicode/utf8"

	"github.com/tidwall/gjson"
)

const doctorStatusURL = "https://status.openai.com/api/v1/summary"

// doctorStatusSummary describes public, aggregate events, not account readiness.
type doctorStatusSummary struct {
	OngoingIncidents       int `json:"ongoing_incidents"`
	InProgressMaintenances int `json:"in_progress_maintenances"`
	ScheduledMaintenances  int `json:"scheduled_maintenances"`
	Notices                int `json:"notices"`
}

// The status request is separate from the API client: it sends no API credential,
// profile headers, cookies or client certificate, and never follows redirects.
func newDoctorStatusClient() *http.Client {
	return &http.Client{
		Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func checkPublicStatus(ctx context.Context) (doctorCheck, error) {
	client := newDoctorStatusClient()
	defer client.CloseIdleConnections()
	return probePublicStatus(ctx, client, doctorStatusURL)
}

func probePublicStatus(ctx context.Context, client *http.Client, endpoint string) (doctorCheck, error) {
	check := doctorCheck{
		Name: "service_status", Status: "error", Operation: "GET public status summary",
		Reason: "unavailable",
		Detail: "Public status is unknown. Visit https://status.openai.com/ for details.",
	}
	probeCtx, cancel := context.WithTimeout(ctx, doctorTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return check, nil
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return check, ctx.Err()
		}
		return check, nil
	}
	defer resp.Body.Close()
	check.HTTPStatus = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		return check, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, doctorInspectionBytes+1))
	if ctx.Err() != nil {
		return check, ctx.Err()
	}
	if err != nil || len(body) > doctorInspectionBytes {
		check.Reason = "invalid_response"
		return check, nil
	}
	summary, ok := parsePublicStatus(body)
	if !ok {
		check.Reason = "invalid_response"
		return check, nil
	}
	check.StatusSummary = &summary
	check.Status = "ok"
	check.Reason = "no_events"
	if summary.OngoingIncidents+summary.InProgressMaintenances+summary.ScheduledMaintenances+summary.Notices > 0 {
		check.Status = "warning"
		check.Reason = "events_reported"
	}
	check.Detail = fmt.Sprintf("Public aggregate: %d ongoing incidents, %d in-progress and %d scheduled maintenances, %d notices. See https://status.openai.com/. This does not verify your account or workload.", summary.OngoingIncidents, summary.InProgressMaintenances, summary.ScheduledMaintenances, summary.Notices)
	return check, nil
}

func parsePublicStatus(body []byte) (doctorStatusSummary, bool) {
	var summary doctorStatusSummary
	if !utf8.Valid(body) || !gjson.ValidBytes(body) {
		return summary, false
	}
	fields := doctorObject(gjson.ParseBytes(body))
	if fields == nil || fields["page_title"].Str != "OpenAI" || fields["page_url"].Str != "https://status.openai.com/" {
		return summary, false
	}
	targets := []struct {
		name  string
		count *int
	}{
		{"ongoing_incidents", &summary.OngoingIncidents},
		{"in_progress_maintenances", &summary.InProgressMaintenances},
		{"scheduled_maintenances", &summary.ScheduledMaintenances},
		{"notices", &summary.Notices},
	}
	for _, target := range targets {
		value := fields[target.name]
		if !value.IsArray() {
			return doctorStatusSummary{}, false
		}
		valid := true
		value.ForEach(func(_, item gjson.Result) bool {
			if doctorObject(item) == nil {
				valid = false
				return false
			}
			*target.count++
			return true
		})
		if !valid {
			return doctorStatusSummary{}, false
		}
	}
	return summary, true
}
