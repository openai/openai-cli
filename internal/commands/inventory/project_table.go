package inventory

import (
	"fmt"
	"slices"
	"strings"

	"github.com/openai/openai-cli/internal/output/listview"
)

// Size columns before the first read. Rows stream in project order without
// buffering reports or truncating an ID, a count, or a configured policy.
type projectTable struct {
	header     string
	idWidth    int
	statuses   map[string]int
	incomplete int
}

func newProjectTable(projects []inventoryProject, selected []string, width int) *projectTable {
	if len(projects) == 0 {
		return nil
	}
	idWidth := len("Project ID")
	for _, p := range projects {
		idWidth = max(idWidth, len(p.id)) // Validated IDs are ASCII.
	}
	if idWidth >= width {
		return nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%-*s", idWidth, "Project ID")
	for _, f := range families {
		if !slices.Contains(selected, f.name) {
			continue
		}
		switch {
		case f.name == "project":
			b.WriteString("   Status  ") // Reserve space for Archived.
		case f.single:
			return nil // Policy values need the labeled view.
		default:
			fmt.Fprintf(&b, "   %7s", familyLabels[f.name])
		}
	}
	// The labeled view also explains parent discovery and per-store failures.
	if b.Len() > width || slices.Contains(selected, vectorFilesFamily.name) {
		return nil
	}
	return &projectTable{header: strings.TrimRight(b.String(), " ") + "\n", idWidth: idWidth, statuses: make(map[string]int)}
}

func (t *projectTable) row(r report, style listview.Style) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-*s", t.idWidth, r.Scope.ProjectID)
	var failed []familyResult
	for _, f := range r.Families {
		if !f.Selected {
			continue
		}
		if !f.Complete {
			failed = append(failed, f)
		}
		if f.Name == "project" {
			status := projectStatus(f)
			t.statuses[status]++
			fmt.Fprintf(&b, "   %-8s", status)
			continue
		}
		// The largest possible count (100,000) and both warnings fit seven cells.
		width := max(7, len(familyLabels[f.Name]))
		value := itemCount(len(f.Items))
		if !f.Complete {
			value = "Unknown"
			if len(f.Items) > 0 {
				value = "Partial"
			}
		}
		fmt.Fprintf(&b, "   %*s", width, value)
	}
	row := strings.TrimRight(b.String(), " ") + "\n"
	if len(failed) == 0 {
		return row
	}
	t.incomplete++
	var details strings.Builder
	writeIncomplete(&details, failed, style, false, true)
	return row + details.String()
}

func (t *projectTable) totals(d discovery, style listview.Style, width int) string {
	label := "selected"
	if d.Status == "complete" {
		label = "visible"
	}
	count := fmt.Sprintf("  %d %s", d.Count, label)
	out := style.Label("Projects") + count
	used := len("Projects") + len(count)
	for _, status := range []string{"Active", "Archived", "Unknown"} {
		if n := t.statuses[status]; n != 0 {
			part := fmt.Sprintf("%d %s", n, strings.ToLower(status))
			const gap = 5 // Two spaces on each side of the separator.
			if used+gap+len(part) > width {
				out += "\n" + part
				used = len(part)
			} else {
				out += "  ·  " + part
				used += gap + len(part)
			}
		}
	}
	if t.incomplete > 0 {
		out += "\n" + style.Warning(fmt.Sprintf("Incomplete projects  %d of %d", t.incomplete, d.Count))
	}
	return out + "\n"
}
