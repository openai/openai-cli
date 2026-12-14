package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/itchyny/json2yaml"
	"github.com/openai/openai-cli/internal/clihelp"
	"github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/listview"
	"github.com/urfave/cli/v3"
)

type projectSelection struct {
	mode     string
	projects []inventoryProject
}

type inventoryProject struct {
	id     string
	listed map[string]any
}

func (s projectSelection) multi() bool { return s.mode != "explicit_project_id" }

func (s projectSelection) exportSelection() string {
	if s.mode == "all_visible_projects" {
		return "--all-projects"
	}
	ids := make([]string, len(s.projects))
	for i, p := range s.projects {
		ids[i] = p.id
	}
	return "--projects " + strings.Join(ids, ",")
}

func validProject(id string, secrets []string) bool {
	return strings.HasPrefix(id, "proj_") && len(id) > len("proj_") && safeToken(id, secrets)
}

func selectProjects(cmd *cli.Command, secrets []string) (projectSelection, error) {
	var s projectSelection
	var ids []string
	switch {
	case cmd.IsSet("project-id") && !cmd.IsSet("projects") && !cmd.Bool("all-projects"):
		s.mode, ids = "explicit_project_id", []string{cmd.String("project-id")}
	case cmd.IsSet("projects") && !cmd.IsSet("project-id") && !cmd.Bool("all-projects"):
		s.mode, ids = "explicit_projects", cmd.StringSlice("projects")
	case cmd.Bool("all-projects") && !cmd.IsSet("project-id") && !cmd.IsSet("projects"):
		return projectSelection{mode: "all_visible_projects"}, nil
	}
	if len(ids) == 0 {
		return s, localError("Inventory requires exactly one of --project-id, --projects or --all-projects.")
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if seen[id] || !validProject(id, secrets) {
			return s, localError("Inventory requires distinct, literal proj_ project IDs.")
		}
		seen[id] = true
		s.projects = append(s.projects, inventoryProject{id: id})
	}
	return s, nil
}

type discovery struct {
	Mode       string `json:"mode"`
	Status     string `json:"status"`
	Pages      int    `json:"pages"`
	HTTPStatus int    `json:"http_status,omitempty"`
	Count      int    `json:"count"`
}

func (s *projectSelection) discover(ctx context.Context, secrets []string, read readPage, includeProject bool) discovery {
	if s.mode != "all_visible_projects" {
		return discovery{Mode: s.mode, Status: "explicit", Count: len(s.projects)}
	}
	c := collector{read: read, secrets: secrets}
	remaining := maxPagesPerFamily
	f := projectFamily
	f.name, f.single = "projects", false
	if !includeProject {
		f.numbers, f.enums = nil, nil
	}
	result := c.pages(ctx, f, "", &remaining)
	for _, item := range result.Items {
		p := inventoryProject{id: item["id"].(string)}
		if includeProject {
			p.listed = item
		}
		s.projects = append(s.projects, p)
	}
	return discovery{s.mode, result.Status, result.Pages, result.HTTPStatus, len(s.projects)}
}

// YAML uses the JSON projection, including its field names and omission rules.
func encodeReport(w io.Writer, format string, value any) error {
	if format == "json" {
		return json.NewEncoder(w).Encode(value)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json2yaml.Convert(w, bytes.NewReader(data))
}

// Stream one report at a time. A large first project cannot consume the
// next project's record allowance. Keep interrupt handling off blocked sinks.
func writeReports(parent context.Context, root *cli.Command, targets projectSelection, target scope, selected, secrets []string, reader func(string) readPage, format string) (bool, error) {
	w := output.Writer{Context: context.WithoutCancel(parent), Sink: root.Writer}
	writeError := localError("Could not write inventory. Check the output file or pipe; output may be incomplete.")
	cancelled := localError("Inventory canceled. Output may be incomplete; check the exit status before using it.")
	complete, stopped := true, false
	var table *projectTable
	var d discovery
	var style listview.Style
	var invocation string
	var layout summaryLayout
	if format == "text" {
		style, layout = listview.ReportStyle(root.Writer), layoutFor(root.Writer)
		invocation = clihelp.DisplayInvocation(root)
	}
	if targets.multi() {
		ctx, finish, cleanup := inventoryInterruptContext(parent)
		d = targets.discover(ctx, secrets, reader(""), slices.Contains(selected, "project"))
		finish()
		stopped = ctx.Err() != nil
		cleanup()
		complete = d.Status == "complete" || d.Status == "explicit"
		var err error
		switch format {
		case "json":
			data, _ := json.Marshal(d) // Only strings and integers.
			_, err = fmt.Fprintf(w, `{"schema_version":1,"discovery":%s,"projects":[`, data)
		case "yaml":
			err = encodeReport(w, format, map[string]any{"schema_version": 1, "discovery": d})
			if err == nil {
				_, err = w.WriteString("projects:\n")
			}
		default:
			if complete {
				table = newProjectTable(targets.projects, selected, layout.width)
			}
			if table != nil {
				_, err = w.WriteString(style.Label(table.header))
			} else {
				_, err = w.WriteString(discoverySummary(d, style))
			}
		}
		if err != nil {
			return false, writeError
		}
	}
	written := 0
	for _, project := range targets.projects {
		if (stopped || parent.Err() != nil) && targets.multi() {
			break
		}
		target.ProjectID = project.id
		ctx, finish, cleanup := inventoryInterruptContext(parent)
		r := collectInventory(ctx, target, selected, secrets, reader(project.id), project.listed)
		finish()
		stopped = stopped || ctx.Err() != nil
		cleanup()
		complete = complete && r.Complete
		var err error
		switch {
		case table != nil:
			_, err = w.WriteString(table.row(r, style))
		case format == "text":
			if written > 0 {
				_, err = w.WriteString("\n")
			}
			if err == nil {
				_, err = w.WriteString(layout.renderSummary(r, invocation, style))
			}
		case targets.multi() && format == "yaml":
			err = encodeReport(w, format, []report{r})
		default:
			if written > 0 {
				_, err = w.WriteString(",")
			}
			if err == nil {
				err = encodeReport(w, format, r)
			}
		}
		if err != nil {
			return false, writeError
		}
		written++
	}
	complete = complete && !stopped && parent.Err() == nil && written == len(targets.projects)
	if targets.multi() {
		var err error
		switch format {
		case "text":
			if written > 0 && !stopped && parent.Err() == nil {
				if table != nil {
					_, err = w.WriteString("\n" + table.totals(d, style, layout.width))
				}
				if err == nil {
					_, err = w.WriteString(layout.exportHint(invocation, targets.exportSelection(), selected, style))
				}
			}
		case "json":
			_, err = fmt.Fprintf(w, "],\"complete\":%t}\n", complete)
		case "yaml":
			if written == 0 {
				_, err = w.WriteString("  []\n")
			}
			if err == nil {
				_, err = fmt.Fprintf(w, "complete: %t\n", complete)
			}
		}
		if err != nil {
			return false, writeError
		}
	}
	if stopped || parent.Err() != nil {
		return false, cancelled
	}
	return complete, nil
}
