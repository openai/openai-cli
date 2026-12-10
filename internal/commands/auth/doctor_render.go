package auth

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/term"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	cliterminal "github.com/openai/openai-cli/internal/terminal"
)

func writeDoctorReport(ctx context.Context, writer io.Writer, format string, report doctorReport) error {
	out := output.Writer{Context: ctx, Sink: writer}
	if format == "json" {
		return json.NewEncoder(out).Encode(report)
	}
	if file, ok := writer.(*os.File); ok && cliterminal.AutomaticPresentation(format, term.IsTerminal(file.Fd()), os.Getenv) {
		style := listview.NewHeadingStyle(cliterminal.ColorProfile(file, os.Environ(), true), os.Getenv("COLORFGBG"))
		width, _, err := term.GetSize(file.Fd())
		if err != nil || width <= 0 {
			width = 80
		}
		_, err = fmt.Fprint(out, renderDoctorTerminal(report, style, width))
		return err
	}
	for _, check := range report.Checks {
		if _, err := fmt.Fprintf(out, "%s: %s - %s\n", check.Name, check.Status, check.Detail); err != nil {
			return err
		}
	}
	_, err := io.WriteString(out, renderDoctorSources(report.Sources, listview.Style{}, 0))
	return err
}

func renderDoctorSources(sources doctorSources, style listview.Style, width int) string {
	if sources.BaseURL.Source == "" {
		return ""
	}
	var b strings.Builder
	if width > 0 {
		fmt.Fprintln(&b, "\n"+style.Label("Sources"))
	}
	for _, field := range []struct {
		label   string
		setting doctorSource
	}{
		{"Profile", sources.Profile}, {"Base URL", sources.BaseURL}, {"API credential", sources.API},
		{"Organization", sources.Organization}, {"Project", sources.Project},
	} {
		setting := field.setting
		detail := sourceLabel(setting.Source)
		if setting.Empty {
			detail += " (empty)"
		}
		if len(setting.Overrides) > 0 {
			names := make([]string, len(setting.Overrides))
			for i, name := range setting.Overrides {
				names[i] = sourceLabel(name)
			}
			detail += " overrides " + strings.Join(names, ", ")
		}
		if width > 0 {
			line := "  " + field.label + ": " + detail
			fmt.Fprintln(&b, ansi.Wrap(line, width, ""))
		} else {
			fmt.Fprintf(&b, "%s source: %s\n", field.label, detail)
		}
	}
	return b.String()
}

// Keep interactive summaries separate from the stable text and JSON details.
func (check doctorCheck) terminalSummary() (label, detail string) {
	switch check.Name {
	case "configuration":
		return "Configuration", "Profile and base URL resolved."
	case "api_credential":
		if check.Status == "warning" {
			return "API credential", "Not configured."
		}
		return "API credential", "Configured but not verified."
	case "transport":
		if check.Status == "warning" {
			return "Transport", "HTTP on a local endpoint."
		}
		return "Transport", "HTTPS"
	case "service_status":
		return "Public status", check.Detail
	case "online":
		return "Model list", check.Detail
	case "network":
		switch check.Status {
		case "skipped":
			return "Network", "Add --network for a direct TCP check."
		case "ok":
			return "Network", "TCP connected. No HTTP, TLS, proxy, authentication, or service health checks."
		case "error":
			return "Network", "TCP connection failed. Check the host and network access."
		}
	}
	return check.Name, check.Detail
}

func renderDoctorTerminal(report doctorReport, style listview.Style, width int) string {
	var b strings.Builder
	title, mode := "Local doctor", "direct TCP"
	hasStatus := slices.ContainsFunc(report.Checks, func(c doctorCheck) bool { return c.Name == "service_status" })
	if report.Offline {
		mode = "offline"
	} else if slices.ContainsFunc(report.Checks, func(c doctorCheck) bool { return c.Name == "online" }) {
		title, mode = "Doctor", "online"
		if hasStatus {
			mode = "online + public status"
		}
	} else if hasStatus {
		title, mode = "Doctor", "public status"
		if slices.ContainsFunc(report.Checks, func(c doctorCheck) bool { return c.Name == "network" && c.Status != "skipped" }) {
			mode = "direct TCP + public status"
		}
	}
	fmt.Fprintln(&b, ansi.Wrap(style.Label(title)+"  "+style.Note(mode), width, ""))
	b.WriteByte('\n')
	var missingCredential bool
	for _, check := range report.Checks {
		label, detail := check.terminalSummary()
		if check.Name == "api_credential" && check.Status == "warning" {
			missingCredential = true
		}
		// Leave room for a full line of guidance or stack it below the result.
		const labelWidth, statusWidth = 14, 7
		indent := 2 + labelWidth + 2 + statusWidth + 2
		if width-indent < 37 {
			fmt.Fprintln(&b, ansi.Wrap(label+": "+check.Status, width, ""))
			indent = min(2, width-1)
			b.WriteString(strings.Repeat(" ", indent))
		} else {
			fmt.Fprintf(&b, "  %s  %-*s  ", fmt.Sprintf("%-*s", labelWidth, label), statusWidth, check.Status)
		}
		padding := strings.Repeat(" ", indent)
		fmt.Fprintln(&b, strings.ReplaceAll(ansi.Wrap(detail, width-indent, ""), "\n", "\n"+padding))
	}
	b.WriteString(renderDoctorSources(report.Sources, style, width))
	if missingCredential {
		b.WriteByte('\n')
		if report.setupCommand == "" {
			fmt.Fprintln(&b, ansi.Wrap("Run the same executable with help setup to configure your API key.", width, ""))
		} else {
			fmt.Fprintln(&b, style.Label(ansi.Wrap("Set up your API key", width, "")))
			// Let the terminal soft-wrap a long command without changing its bytes.
			if ansi.StringWidth(report.setupCommand)+2 <= width {
				b.WriteString("  ")
			}
			fmt.Fprintln(&b, report.setupCommand)
		}
	}
	return b.String()
}
