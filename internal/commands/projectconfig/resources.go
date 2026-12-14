package projectconfig

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Keep request fields and destructive operations closed over the reviewed API
// schemas. The manifest never supplies an HTTP method, URL or arbitrary body.
type contract struct {
	collection string
	object     string
	fields     map[string]any // Value to send when a previously managed field disappears.
	effect     string
	admin      bool
}

var kinds = map[string]contract{
	"agent":                {"agents", "agent", map[string]any{"model": nil, "name": nil, "instructions": nil, "metadata": map[string]any{}}, "delete agent", false},
	"environment-template": {"agents/environments/templates", "agent.environment.template", map[string]any{"name": nil, "skills": []any{}}, "delete environment template", false},
	"skill":                {"skills", "skill", nil, "delete skill and versions", false},
	"vault":                {"vaults", "vault", map[string]any{"name": nil, "metadata": map[string]any{}}, "delete vault and credentials permanently", false},
	"vector-store":         {"vector_stores", "vector_store", map[string]any{"name": nil}, "delete vector store and its index", false},
	"project":              {"organization/projects", "organization.project", map[string]any{"name": nil}, "archive project and disable access permanently", true},
	"project-user":         {"", "organization.project.user", map[string]any{"role": nil}, "remove project access", true},
}

var badFields = errors.New("Check the managed fields and their values for this resource kind.")

func (r *resource) validate(project string) error {
	c, ok := kinds[r.Kind]
	if !ok {
		return errors.New("Unsupported kind. Use project, project-user, agent, skill, environment-template, vault or vector-store.")
	}
	if r.Ownership != "create" && r.Ownership != "adopt" {
		return errors.New("Specify ownership as create or adopt.")
	}
	if (r.Ownership == "adopt") != (r.ID != "") || r.ID != "" && !token.MatchString(r.ID) {
		return errors.New("Supply an existing ID only for explicit adoption.")
	}
	if r.ID != "" {
		if _, err := routeFor(r.Kind, project, r.ID); err != nil && r.Kind != "project-user" {
			return badFields
		}
	}
	if r.Kind != "project-user" && (r.ProjectRef != "" || r.UserID != "") {
		return badFields
	}
	if !c.admin && project == "" {
		return errors.New("This resource requires a project target.")
	}
	if r.Kind == "skill" {
		if len(r.Fields) != 0 || r.ID != "" || (r.Directory == "") == (r.Bundle == "") || r.Directory != "" && r.SHA256 != "" || r.Bundle != "" && (len(r.SHA256) != 64 || len(r.Files) > 0) {
			return errors.New("A new skill requires a directory or a bundle with a SHA-256 pin.")
		}
		return nil
	}
	if r.Directory != "" || r.Files != nil || r.Bundle != "" || r.SHA256 != "" {
		return badFields
	}
	if r.Fields == nil {
		return errors.New("Declare fields explicitly. Use an empty map only to release optional managed fields.")
	}
	switch r.Kind {
	case "project":
		if r.ID != project {
			return errors.New("Adopt the selected project by ID. Create new projects only with an organization target.")
		}
	case "project-user":
		if (project == "") == (r.ProjectRef == "") || !token.MatchString(r.UserID) || !strings.HasPrefix(r.UserID, "user") || r.ID != "" && r.ID != r.UserID {
			return errors.New("Specify a user ID and exactly one project target or project_ref.")
		}
	}
	for key, v := range r.Fields {
		if _, ok := c.fields[key]; !ok {
			return badFields
		}
		switch key {
		case "name", "instructions", "model", "role":
			if v == nil && clearable(r.Kind, key) {
				continue
			}
			s, ok := v.(string)
			if !ok {
				return badFields
			}
			switch key {
			case "name":
				if (r.Kind != "agent" && strings.TrimSpace(s) == "") || r.Kind == "agent" && utf8.RuneCountInString(s) > 128 || r.Kind == "environment-template" && utf8.RuneCountInString(s) > 256 || r.Kind == "vault" && (len(s) > 256 || s != strings.TrimSpace(s)) {
					return badFields
				}
			case "model":
				if strings.TrimSpace(s) == "" {
					return badFields
				}
			case "role":
				if s != "owner" && s != "member" {
					return badFields
				}
			}
		case "metadata":
			if v == nil && r.Kind == "agent" {
				r.Fields[key] = map[string]any{}
				continue
			}
			md, ok := v.(map[string]any)
			if !ok || len(md) > 16 {
				return badFields
			}
			for k, val := range md {
				str, ok := val.(string)
				if !ok || k == "" || utf8.RuneCountInString(k) > 64 || utf8.RuneCountInString(str) > 512 || sensitiveField(k) {
					return badFields
				}
			}
		case "skills":
			if v == nil {
				r.Fields[key] = []any{}
				continue
			}
			refs, ok := v.([]any)
			if !ok || len(refs) > 200 {
				return badFields
			}
			seen := map[string]bool{}
			for _, item := range refs {
				name, ok := item.(string)
				if !ok || seen[name] {
					return badReference
				}
				seen[name] = true
			}
		}
	}
	required := map[string]string{"agent": "model", "project": "name", "project-user": "role", "vector-store": "name"}[r.Kind]
	if required != "" && r.Fields[required] == nil {
		return fmt.Errorf("Declare a non-null %s field.", required)
	}
	return nil
}

func clearable(kind, key string) bool {
	return key == "instructions" || key == "metadata" || key == "skills" || key == "name" && kind != "project" && kind != "vector-store"
}

func sensitiveField(name string) bool {
	n := strings.NewReplacer("-", "", "_", "", " ", "").Replace(strings.ToLower(name))
	for _, part := range []string{"password", "token", "secret", "apikey", "authorization", "privatekey", "credential"} {
		if strings.Contains(n, part) {
			return true
		}
	}
	return false
}
