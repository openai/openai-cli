package transform

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openai/openai-cli/internal/readable"
	"github.com/tidwall/gjson"
)

// ProjectRecordTimestamps formats the documented timestamp fields that a
// readable record displays. The source identifies the API record even if a
// summary removed its discriminator. Keep raw values for data formats.
func ProjectRecordTimestamps(ctx context.Context, source, displayed gjson.Result, route Route) (gjson.Result, error) {
	resource, ok := strings.CutPrefix(route.Operation, "(resource) ")
	resource, method, hasMethod := strings.Cut(resource, " > (method) ")
	if !ok || !hasMethod || method == "delete" || !source.IsObject() ||
		(route.OutputKind != OutputResponse && route.OutputKind != OutputPageItem) {
		return displayed, ctx.Err()
	}
	object := source.Get("object")
	if object.Exists() && object.Type != gjson.String {
		return displayed, ctx.Err()
	}
	fields := timestampFields(resource, method, object.Str)
	return projectTimestampFields(ctx, displayed, fields, object.Str == "response")
}

// These fields are absolute timestamps in the API record schemas. Metadata
// and payloads can contain the same field names without timestamp semantics.
func timestampFields(resource, method, object string) string {
	var objects, fields string
	switch resource {
	case "admin.organization.users":
		objects, fields = "organization.user", "added_at created api_key_last_used_at user.banned_at"
	case "admin.organization.projects.users":
		objects, fields = "organization.project.user", "added_at"
	case "admin.organization.users.roles", "admin.organization.groups.roles",
		"admin.organization.projects.users.roles", "admin.organization.projects.groups.roles":
		if method == "retrieve" || method == "list" {
			fields = "created_at updated_at"
		}
	case "admin.organization.projects":
		objects, fields = "organization.project", "created_at archived_at"
	case "admin.organization.invites":
		objects, fields = "organization.invite", "created_at expires_at accepted_at"
	case "admin.organization.admin_api_keys":
		objects, fields = "organization.admin_api_key", "created_at expires_at last_used_at owner.created_at"
	case "admin.organization.projects.api_keys":
		objects, fields = "organization.project.api_key", "created_at expires_at last_used_at owner.user.created_at owner.service_account.created_at"
	case "admin.organization.projects.service_accounts":
		objects, fields = "organization.project.service_account", "created_at api_key.created_at"
	case "admin.organization.projects.service_accounts.api_keys":
		objects, fields = "organization.project.service_account.api_key", "created_at expires_at"
	case "admin.organization.certificates", "admin.organization.projects.certificates":
		objects, fields = "certificate organization.certificate organization.project.certificate", "created_at certificate_details.valid_at certificate_details.expires_at"
	case "admin.organization.groups":
		objects, fields = "group", "created_at"
		if object == "" && (method == "retrieve" || method == "create" || method == "update") {
			return fields
		}
	case "admin.organization.projects.groups":
		objects, fields = "project.group", "created_at"
	case "admin.organization.external_storage":
		objects, fields = "organization.external_storage", "created_at"
	case "admin.organization.audit_logs":
		fields = "effective_at"
	case "files":
		objects, fields = "file", "created_at expires_at"
	case "uploads":
		objects, fields = "upload", "created_at expires_at file.created_at file.expires_at"
	case "uploads.parts":
		objects, fields = "upload.part", "created_at"
	case "batches":
		objects, fields = "batch", "created_at in_progress_at finalizing_at completed_at failed_at cancelling_at cancelled_at expired_at expires_at"
	case "vector_stores":
		objects, fields = "vector_store", "created_at expires_at last_active_at"
	case "vector_stores.files":
		objects, fields = "vector_store.file", "created_at"
	case "vector_stores.file_batches":
		objects, fields = "vector_store.files_batch vector_store.file", "created_at"
	case "containers":
		objects, fields = "container", "created_at last_active_at"
	case "containers.files":
		objects, fields = "container.file", "created_at"
	case "responses", "beta.responses":
		if object == "response.compaction" {
			return "created_at"
		}
		objects, fields = "response", "created_at completed_at"
	case "models":
		objects, fields = "model", "created shutdown_date"
	case "chat.completions":
		objects, fields = "chat.completion", "created"
	case "completions":
		objects, fields = "text_completion", "created"
	case "images":
		fields = "created"
	case "webhooks":
		objects, fields = "webhook_endpoint", "created_at updated_at"
	case "beta.assistants":
		objects, fields = "assistant", "created_at"
	case "beta.threads":
		objects, fields = "thread", "created_at"
	case "beta.threads.messages":
		objects, fields = "thread.message", "created_at completed_at incomplete_at"
	case "beta.threads.runs":
		objects, fields = "thread.run", "created_at expires_at started_at cancelled_at failed_at completed_at"
	case "beta.threads.runs.steps":
		objects, fields = "thread.run.step", "created_at expired_at cancelled_at failed_at completed_at"
	case "beta.chatkit.sessions":
		objects, fields = "chatkit.session", "expires_at"
	case "beta.chatkit.threads":
		objects, fields = "chatkit.thread chatkit.thread_item", "created_at"
	case "conversations":
		objects, fields = "conversation", "created_at"
	case "videos":
		objects, fields = "video", "created_at completed_at expires_at"
		if object == "" && (method == "create_character" || method == "get_character") {
			return "created_at"
		}
	case "realtime.client_secrets":
		fields = "expires_at session.expires_at"
	case "audio.voices":
		objects, fields = "audio.voice", "created_at"
	case "audio.voice_consents":
		objects, fields = "audio.voice_consent", "created_at"
	case "skills":
		objects, fields = "skill", "created_at"
	case "skills.versions":
		objects, fields = "skill.version", "created_at"
	case "fine_tuning.jobs":
		objects, fields = "fine_tuning.job", "created_at finished_at estimated_finish"
		if method == "list_events" {
			objects, fields = "fine_tuning.job.event", "created_at"
		}
	case "fine_tuning.jobs.checkpoints":
		objects, fields = "fine_tuning.job.checkpoint", "created_at"
	case "fine_tuning.checkpoints.permissions":
		objects, fields = "checkpoint.permission", "created_at"
	case "content_provenance_checks":
		objects, fields = "content_provenance_check", "created_at"
	case "safety.alerts":
		objects, fields = "safety.alert", "created_at"
	case "safety.cases":
		objects, fields = "safety.case", "created_at"
	}
	if objects == object || object != "" && slices.Contains(strings.Fields(objects), object) {
		return fields
	}
	return ""
}

func projectTimestampFields(ctx context.Context, value gjson.Result, fields string, fractional bool) (gjson.Result, error) {
	if err := ctx.Err(); err != nil {
		return gjson.Result{}, err
	}
	if fields == "" || !value.IsObject() || !gjson.Valid(value.Raw) {
		return value, ctx.Err()
	}
	replacements := collectTimestampFields(ctx, value, strings.Fields(fields))
	slices.SortFunc(replacements, func(a, b gjson.Result) int { return a.Index - b.Index })
	offset := 0
	var out strings.Builder
	for _, field := range replacements {
		if err := ctx.Err(); err != nil {
			return gjson.Result{}, err
		}
		date, ok := formatRecordTimestamp(field, fractional)
		if !ok {
			continue
		}
		start := field.Index - value.Index
		out.WriteString(value.Raw[offset:start])
		out.WriteString(strconv.Quote(date))
		offset = start + len(field.Raw)
	}
	if err := ctx.Err(); err != nil {
		return gjson.Result{}, err
	}
	if offset == 0 {
		return value, nil
	}
	out.WriteString(value.Raw[offset:])
	return gjson.Parse(out.String()), nil
}

// Collect only paths declared by the selected schema. Recursion follows the
// schema, so arbitrarily nested metadata never gets scanned for timestamps.
func collectTimestampFields(ctx context.Context, value gjson.Result, paths []string) []gjson.Result {
	if ctx.Err() != nil || !value.IsObject() {
		return nil
	}
	children := make(map[string][]string, len(paths)+1)
	children["object"] = nil // A duplicate discriminator makes the record ambiguous.
	for _, path := range paths {
		key, child, nested := strings.Cut(path, ".")
		if nested {
			children[key] = append(children[key], child)
		} else {
			children[key] = nil
		}
	}
	fields := make(map[string]gjson.Result, len(children))
	duplicate := false
	value.ForEach(func(key, field gjson.Result) bool {
		if _, wanted := children[key.Str]; wanted {
			_, duplicate = fields[key.Str]
			fields[key.Str] = field
		}
		return !duplicate && ctx.Err() == nil
	})
	if duplicate || ctx.Err() != nil {
		return nil
	}
	var selected []gjson.Result
	for key, field := range fields {
		if child := children[key]; len(child) > 0 {
			if key == "session" && !isRealtimeSession(ctx, field) {
				continue
			}
			if key == "file" && field.Get("object").Str != "file" {
				continue
			}
			selected = append(selected, collectTimestampFields(ctx, field, child)...)
		} else if key == "shutdown_date" && field.Type == gjson.String {
			selected = append(selected, field)
		} else if field.Type == gjson.Number && key != "object" && key != "shutdown_date" &&
			(key != "banned_at" || value.Get("object").Str == "user") {
			selected = append(selected, field)
		}
	}
	return selected
}

func isRealtimeSession(ctx context.Context, value gjson.Result) bool {
	var kind string
	matches := 0
	value.ForEach(func(key, field gjson.Result) bool {
		if key.Str == "type" {
			kind = field.Str
			matches++
		}
		return matches < 2 && ctx.Err() == nil
	})
	if matches != 1 {
		return false
	}
	switch kind {
	case "realtime":
		return value.Get("object").Str == "realtime.session"
	case "transcription":
		return value.Get("object").Str == "realtime.transcription_session"
	default:
		return false
	}
}

func formatRecordTimestamp(field gjson.Result, fractional bool) (string, bool) {
	if field.Type == gjson.String {
		date, err := time.Parse(time.DateOnly, field.Str)
		if err != nil {
			return "", false
		}
		return readable.LocalDate(date), true
	}
	stamp, ok := parseUnixTimestamp(field.Raw, fractional)
	if !ok {
		return "", false
	}
	return readable.LocalTimestamp(stamp), true
}

func parseUnixTimestamp(raw string, fractional bool) (time.Time, bool) {
	if exponent := strings.IndexAny(raw, "eE"); exponent >= 0 {
		if !fractional {
			return time.Time{}, false
		}
		var ok bool
		raw, ok = expandTimestampExponent(raw[:exponent], raw[exponent+1:])
		if !ok {
			return time.Time{}, false
		}
	}
	whole, fraction, hasFraction := strings.Cut(raw, ".")
	seconds, err := strconv.ParseInt(whole, 10, 64)
	// Keep the existing API presentation range from year 0000 through 9999.
	if err != nil || seconds < -62167219200 || seconds > 253402300799 {
		return time.Time{}, false
	}
	var nanos int64
	if hasFraction {
		if !fractional || len(fraction) == 0 || len(fraction) > 9 {
			return time.Time{}, false
		}
		nanos, err = strconv.ParseInt(fraction+"000000000"[:9-len(fraction)], 10, 64)
		if err != nil {
			return time.Time{}, false
		}
		if strings.HasPrefix(raw, "-") {
			nanos = -nanos
		}
	}
	stamp := time.Unix(seconds, nanos)
	return stamp, stamp.UTC().Year() >= 0 && stamp.UTC().Year() <= 9999
}

func expandTimestampExponent(mantissa, exponent string) (string, bool) {
	power, err := strconv.ParseInt(exponent, 10, 16)
	// Within the supported year range there are at most twelve whole
	// digits and nine fractional digits. Bound expansion before allocating.
	if err != nil || len(mantissa) > 23 {
		return "", false
	}
	sign := ""
	if strings.HasPrefix(mantissa, "-") {
		sign, mantissa = "-", mantissa[1:]
	}
	whole, fraction, _ := strings.Cut(mantissa, ".")
	digits := whole + fraction
	point := len(whole) + int(power)
	if point > 12 || len(digits)-point > 9 {
		return "", false
	}
	switch {
	case point <= 0:
		return sign + "0." + strings.Repeat("0", -point) + digits, true
	case point >= len(digits):
		return sign + digits + strings.Repeat("0", point-len(digits)), true
	default:
		return sign + digits[:point] + "." + digits[point:], true
	}
}
