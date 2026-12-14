package inventory

import (
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/output/listview"
)

var familyLabels = map[string]string{
	"project": "Project", "files": "Files", "vector_stores": "Vector stores",
	"vector_store_files": "Vector store files", "users": "Users", "groups": "Groups",
	"service_accounts": "Service accounts", "api_keys": "API keys", "roles": "Roles",
	"certificates": "Certificates", "hosted_tools": "Hosted tools", "model_permissions": "Model permissions",
	"data_retention": "Data retention", "spend_limit": "Spend limit", "spend_alerts": "Spend alerts",
	"health_alert_rules": "Health alert rules", "rate_limits": "Rate limits",
}

// Layout follows the output device, independently of the user's color settings.
type summaryLayout struct {
	width    int
	terminal bool
}

func layoutFor(dst io.Writer) summaryLayout {
	layout := summaryLayout{width: 80}
	if fd, ok := dst.(interface{ Fd() uintptr }); ok && term.IsTerminal(fd.Fd()) {
		layout.terminal = true
		if width, _, err := term.GetSize(fd.Fd()); err == nil && width > 0 {
			layout.width = width
		}
	}
	return layout
}

func discoverySummary(d discovery, style listview.Style) string {
	switch d.Status {
	case "explicit":
		return fmt.Sprintf("%s  %d selected\n\n", style.Label("Projects"), d.Count)
	case "complete":
		return fmt.Sprintf("%s  %d visible, including archived projects\n\n", style.Label("Projects"), d.Count)
	}
	reason := strings.ReplaceAll(d.Status, "_", " ")
	if d.HTTPStatus != 0 {
		reason += fmt.Sprintf(", HTTP %d", d.HTTPStatus)
	}
	value := "Unknown"
	if d.Count > 0 {
		value = fmt.Sprintf("%d found so far", d.Count)
	}
	line := style.Warning("Projects  " + value + " (" + reason + ")")
	if d.Status == "permission_denied" {
		line += "\n  Check Admin API key permissions."
	}
	return line + "\n\n"
}

func projectStatus(f familyResult) string {
	if f.Complete {
		switch f.Items[0]["status"] {
		case "active":
			return "Active"
		case "archived":
			return "Archived"
		}
	}
	return "Unknown"
}

func (layout summaryLayout) renderSummary(r report, invocation string, style listview.Style) string {
	var b strings.Builder
	compact := layout.width < 62
	complete := make(map[string]familyResult)
	var failed []familyResult
	largest := 0
	for _, f := range r.Families {
		if !f.Selected {
			continue
		}
		if f.Complete {
			complete[f.Name] = f
			largest = max(largest, len(f.Items))
		} else {
			failed = append(failed, f)
		}
	}
	if layout.terminal {
		b.WriteString(style.Note("Project") + "  ")
	}
	b.WriteString(style.Label(r.Scope.ProjectID))
	if project, ok := complete["project"]; ok {
		status := projectStatus(project)
		if status == "Unknown" {
			status = "Status unknown"
		}
		b.WriteString("  ·  " + status)
	}
	// A completed read needs no progress counter. Keep the original text for pipes.
	total := len(complete) + len(failed)
	if !layout.terminal {
		checks := "checks"
		if total == 1 {
			checks = "check"
		}
		fmt.Fprintf(&b, "  ·  %d of %d %s complete", len(complete), total, checks)
	} else if len(failed) > 0 {
		warning := "Incomplete inventory"
		if total > 1 {
			warning = fmt.Sprintf("%d of %d checks incomplete", len(failed), total)
		}
		b.WriteString("\n" + style.Warning(warning))
	}
	b.WriteByte('\n')
	writeIncomplete(&b, failed, style, compact, false)

	// Right-align counts across Storage and Access before applying color.
	countWidth := len(itemCount(largest))
	section := func(title string, names ...string) {
		var rows []string
		for _, name := range names {
			f, ok := complete[name]
			if !ok {
				continue
			}
			if title == "Settings" {
				value := settingValue(f)
				if compact && len(value) > 18 {
					rows = append(rows, familyLabels[name]+"\n    "+value)
				} else {
					rows = append(rows, fmt.Sprintf("%-23s%s", familyLabels[name], value))
				}
			} else if layout.terminal {
				rows = append(rows, layout.countRow(f, countWidth, style))
			} else {
				width := 18
				if title == "Access" && !compact && len(rows)%2 == 1 {
					width = 17
				}
				rows = append(rows, fmt.Sprintf("%-*s%7s", width, familyLabels[name], itemCount(len(f.Items))))
			}
		}
		if len(rows) == 0 {
			return
		}
		columns := 1
		if title == "Access" && !compact {
			columns = 2
		}
		fmt.Fprintf(&b, "\n%s\n", style.Label(title))
		for row := range slices.Chunk(rows, columns) {
			if layout.terminal && len(row) == 2 {
				// Only access rows use two columns. Their labels are plain ASCII.
				row[0] = fmt.Sprintf("%-*s", countWidth+2+len("Service accounts"), row[0])
			}
			fmt.Fprintf(&b, "  %s\n", strings.Join(row, "      "))
		}
	}
	section("Storage", "files", "vector_stores", "vector_store_files")
	section("Access", "users", "service_accounts", "groups", "roles", "certificates", "api_keys")
	section("Settings", "hosted_tools", "model_permissions", "data_retention", "spend_limit", "spend_alerts", "health_alert_rules", "rate_limits")

	if r.Scope.ProjectContext == "explicit_project_id" {
		b.WriteString(layout.exportHint(invocation, "--project-id "+r.Scope.ProjectID, r.Filters, style))
	}
	return b.String()
}

func (layout summaryLayout) countRow(f familyResult, width int, style listview.Style) string {
	label, note := familyLabels[f.Name], ""
	switch f.Name {
	case "files":
		label = "Uploaded files"
	case "vector_stores":
		note = "  (file search)"
	case "vector_store_files":
		label, note = "File attachments", "  (across stores)"
	}
	row := fmt.Sprintf("%*s  %s", width, itemCount(len(f.Items)), label)
	if note != "" && 2+len(row)+len(note) <= layout.width {
		row += style.Note(note)
	}
	return row
}

func (layout summaryLayout) exportHint(invocation, selection string, filters []string, style listview.Style) string {
	var b strings.Builder
	label := "For records and coverage, run"
	if layout.terminal {
		label = "Export details as JSON"
	}
	fmt.Fprintf(&b, "\n%s\n  %s inventory export %s", style.Note(label), invocation, selection)
	if len(filters) != len(families) || slices.Contains(filters, vectorFilesFamily.name) {
		names := make([]string, len(filters))
		for i, name := range filters {
			names[i] = selector(name)
		}
		b.WriteString(" --only " + strings.Join(names, ","))
	}
	b.WriteByte('\n')
	return b.String()
}

func writeIncomplete(b *strings.Builder, failed []familyResult, style listview.Style, compact, table bool) {
	var api, admin bool
	for _, f := range failed {
		reason := strings.ReplaceAll(f.Status, "_", " ")
		if f.HTTPStatus != 0 {
			reason += fmt.Sprintf(", HTTP %d", f.HTTPStatus)
		}
		value := "Unknown"
		if len(f.Items) > 0 {
			value = itemCount(len(f.Items)) + " found so far"
		}
		line := fmt.Sprintf("%s   %s (%s)", familyLabels[f.Name], value, reason)
		if table {
			line = "  " + familyLabels[f.Name] + "   " + reason
			if len(f.Items) > 0 {
				line += " (" + value + ")"
			}
		} else if compact {
			line = fmt.Sprintf("%s   %s\n  %s", familyLabels[f.Name], value, reason)
		}
		if !table {
			b.WriteByte('\n')
		}
		fmt.Fprintln(b, style.Warning(line))
		if f.Status == "permission_denied" {
			if f.Name == "files" || f.Name == "vector_stores" {
				api = true
			} else {
				admin = true
			}
		}
		if f.ParentDiscovery != nil {
			done := 0
			for _, p := range *f.Parents {
				if p.Complete {
					done++
				}
				if p.Status == "permission_denied" {
					api = true
				}
			}
			fmt.Fprintf(b, "  Store discovery: %s. File checks complete for %d of %d known stores.\n", strings.ReplaceAll(f.ParentDiscovery.Status, "_", " "), done, len(*f.Parents)+*f.UnattemptedParents)
			if *f.UnattemptedParents > 0 {
				fmt.Fprintf(b, "  Stores without a result: %d\n", *f.UnattemptedParents)
			}
		}
	}
	if api || admin {
		key := "API key"
		if api && admin {
			key = "API key and Admin API key"
		} else if admin {
			key = "Admin API key"
		}
		indent := "  "
		if compact || table {
			fmt.Fprintf(b, "  Check %s permissions.\n", key)
			return
		}
		if len(failed) == 1 {
			indent = strings.Repeat(" ", len(familyLabels[failed[0].Name])+3)
		}
		fmt.Fprintf(b, "%sCheck %s permissions for this project.\n", indent, key)
	}
}

// Counts cannot exceed maxTotalItems (100,000).
func itemCount(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}
	return fmt.Sprintf("%d,%03d", n/1000, n%1000)
}

// Only complete, validated singletons reach the settings below.
func settingValue(f familyResult) string {
	switch f.Name {
	case "hosted_tools":
		tools := f.Items[0]
		enabled := 0
		for _, tool := range tools {
			if tool.(map[string]any)["enabled"] == true {
				enabled++
			}
		}
		return fmt.Sprintf("%d of %d enabled", enabled, len(tools))
	case "model_permissions":
		policy := f.Items[0]
		n := len(policy["model_ids"].([]string))
		models := "models"
		if n == 1 {
			models = "model"
		}
		return fmt.Sprintf("%s %s on the %s", itemCount(n), models, strings.ReplaceAll(policy["mode"].(string), "_", " "))
	case "data_retention":
		kind := strings.ReplaceAll(f.Items[0]["type"].(string), "_", " ")
		return strings.ToUpper(kind[:1]) + kind[1:]
	case "spend_limit":
		limit := f.Items[0]
		status := "inactive"
		if limit["enforcement"].(map[string]any)["status"] == "enforcing" {
			status = "enforced"
		}
		// Format cents without rounding or negating the minimum int64.
		cents := limit["threshold_amount"].(int64)
		dollars, remainder := cents/100, cents%100
		sign := ""
		if cents < 0 {
			sign, dollars, remainder = "-", -dollars, -remainder
		}
		amount := sign + "$" + strconv.FormatInt(dollars, 10)
		if remainder != 0 {
			amount += fmt.Sprintf(".%02d", remainder)
		}
		return amount + " USD/month (" + status + ")"
	default:
		return itemCount(len(f.Items))
	}
}
