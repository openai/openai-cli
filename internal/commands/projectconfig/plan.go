package projectconfig

import (
	"context"
	"errors"
	"maps"
	"slices"
)

type options struct {
	Force          bool `json:"force"`
	Upgrade        bool `json:"upgrade"`
	Prune          bool `json:"prune"`
	Archive        bool `json:"archive_projects"`
	CredentialLoss bool `json:"allow_credential_loss"`
}

type operation struct {
	Key        string   `json:"resource"`
	Kind       string   `json:"kind"`
	Action     string   `json:"action"`
	Ownership  string   `json:"ownership"`
	ID         string   `json:"id,omitempty"`
	Project    string   `json:"project,omitempty"`
	ProjectRef string   `json:"project_ref,omitempty"`
	Version    string   `json:"version,omitempty"`
	Origin     string   `json:"origin,omitempty"`
	Role       string   `json:"role,omitempty"`
	Depends    []string `json:"depends_on,omitempty"`
	Set        []string `json:"set,omitempty"`
	Clear      []string `json:"clear,omitempty"`
	Before     string   `json:"before_sha256,omitempty"`
	Drift      bool     `json:"drift,omitempty"`
	Effect     string   `json:"effect,omitempty"`
	Reason     string   `json:"reason,omitempty"`
}

type plan struct {
	Version    int         `json:"version"`
	Target     binding     `json:"target"`
	Inputs     string      `json:"inputs_sha256"`
	Base       string      `json:"state_sha256"`
	Options    options     `json:"options"`
	Status     string      `json:"status"`
	Operations []operation `json:"operations"`
	Approval   string      `json:"approval_sha256,omitempty"`
}

func (p plan) checksum() string { p.Approval = ""; return digest(p) }

func (o operation) block(reason string) operation {
	o.Action = "blocked"
	o.Reason = reason
	return o
}

func (o operation) deletes() bool { return o.Action == "prune" || o.Action == "archive" }

func buildPlan(ctx context.Context, m *manifest, a *api, st state, opts options) (plan, error) {
	p := plan{Version: 1, Target: a.target, Inputs: m.fingerprint, Base: digest(st), Options: opts, Status: "ready", Operations: []operation{}}
	if st.Pending != nil {
		p.Status = "blocked"
		kind := st.Resources[st.Pending.Key].Kind
		if r := m.Resources[st.Pending.Key]; r != nil {
			kind = r.Kind
		}
		p.Operations = append(p.Operations, operation{Action: "blocked", Kind: kind, Key: st.Pending.Key, Reason: "resume_previous_plan"})
		return p, nil
	}
	owners := map[string]string{}
	history := map[string]*resource{}
	for key, v := range st.Resources {
		_, ok := kinds[v.Kind]
		if !ok || !localPath(key) || !a.validID(v.ID) ||
			v.Project != "" && !a.validID(v.Project) || v.Version != "" && !a.validVersion(v.Version) ||
			v.Ownership != "adopt" && v.Ownership != "create" || secret([]byte(key+v.Origin), a.secrets) {
			return p, errState
		}
		history[key] = &resource{Kind: v.Kind, Depends: v.Depends}
		identity := v.Kind + "/" + v.Project + "/" + v.ID
		if owners[identity] != "" {
			return p, errState
		}
		owners[identity] = key
	}
	previous, err := ordered(history)
	if err != nil {
		return p, errState
	}
	slices.Reverse(previous)
	pending := map[string]bool{}
	add := func(op operation) {
		if op.Action == "blocked" {
			p.Status = "blocked"
		}
		p.Operations = append(p.Operations, op)
		pending[op.Key] = op.Action != "unchanged"
	}
	for _, key := range m.order {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		r := m.Resources[key]
		old, tracked := st.Resources[key]
		op := operation{Key: key, Kind: r.Kind, Action: "create", ID: r.ID, Project: m.Project, ProjectRef: r.ProjectRef, Ownership: r.Ownership, Depends: r.Depends, Origin: r.origin}
		if r.ProjectRef != "" {
			op.Project = st.Resources[r.ProjectRef].ID
		}
		if r.Kind == "project-user" {
			op.ID = r.UserID
			op.Role = r.Fields["role"].(string)
		}
		if tracked {
			if old.Kind != r.Kind || old.Ownership != r.Ownership || old.Project != op.Project || op.ID != "" && old.ID != op.ID {
				add(op.block("identity_changed"))
				continue
			}
			op.ID = old.ID
			if r.Bundle != "" && r.origin == old.Origin && r.digest != old.Local {
				add(op.block("bundle_content_mismatch"))
				continue
			}
			if r.Kind == "skill" && r.origin != old.Origin && !opts.Upgrade {
				add(op.block("upgrade_required"))
				continue
			}
		}
		if op.ID != "" {
			scope := op.Project
			if op.ProjectRef != "" && scope == "" {
				scope = "@" + op.ProjectRef
			}
			identity := op.Kind + "/" + scope + "/" + op.ID
			if owner := owners[identity]; owner != "" && owner != key {
				add(op.block("already_managed"))
				continue
			}
			owners[identity] = key
		}
		if !a.hasKey(op.Kind) {
			add(op.block("missing_credential"))
			continue
		}
		var current object
		if tracked || op.Ownership == "adopt" {
			current, err = a.get(ctx, op.Kind, op.Project, op.ID)
			if err != nil {
				add(op.block(err.Error()))
				continue
			}
			op.Before = digest(current)
			op.Drift = tracked && op.Before != old.Remote
			if op.Drift && !opts.Force {
				add(op.block("remote_drift"))
				continue
			}
			op.Action = "unchanged"
		} else if op.Kind == "project-user" && op.Project != "" {
			if err = absentUser(ctx, a, op.Project, op.ID); err != nil {
				add(op.block(err.Error()))
				continue
			}
		}
		if r.Kind == "skill" {
			if tracked {
				op.Version = old.Version
				if !a.validVersion(old.Version) {
					add(op.block("unresolved_version"))
					continue
				}
				if old.Local != r.digest || op.Drift {
					op.Action = "update"
				}
			}
			if op.Action != "unchanged" {
				op.Set = slices.Sorted(maps.Keys(r.content))
			}
		} else {
			desired, err := resolve(r, st, pending)
			if err != nil {
				add(op.block("unresolved_reference"))
				continue
			}
			view, err := managedView(current, desired, old)
			if err != nil {
				add(op.block("unsupported_retrieval"))
				continue
			}
			op = diff(op, old, view, desired)
		}
		add(op)
	}
	for _, key := range previous {
		if err := ctx.Err(); err != nil {
			return p, err
		}
		if m.Resources[key] != nil {
			continue
		}
		v := st.Resources[key]
		op := operation{Key: key, Kind: v.Kind, Ownership: v.Ownership, Project: v.Project, ID: v.ID, Version: v.Version, Action: "retain", Depends: v.Depends}
		if !opts.Prune {
			add(op)
			continue
		}
		op.Effect = kinds[v.Kind].effect
		switch {
		case v.Ownership != "create" || v.Protected:
			add(op.block("unowned_resource"))
			continue
		case v.Kind == "vault" && !opts.CredentialLoss:
			add(op.block("credential_loss_requires_approval"))
			continue
		case v.Kind == "project" && !opts.Archive:
			add(op.block("project_archive_requires_approval"))
			continue
		}
		remote, err := a.get(ctx, v.Kind, v.Project, v.ID)
		if err != nil {
			add(op.block(err.Error()))
			continue
		}
		op.Before = digest(remote)
		op.Drift = v.Remote != op.Before
		if op.Drift && !opts.Force {
			add(op.block("remote_drift"))
			continue
		}
		op.Action = "prune"
		if v.Kind == "project" {
			op.Action = "archive"
		}
		add(op)
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	if p.Status == "ready" {
		p.Approval = p.checksum()
	}
	return p, nil
}

// Only an authorized, active parent plus a missing membership permits adding a
// user. A permission failure cannot justify replacing an existing membership.
func absentUser(ctx context.Context, a *api, project, id string) error {
	if _, err := a.get(ctx, "project", "", project); err != nil {
		return err
	}
	_, err := a.get(ctx, "project-user", project, id)
	if err == nil {
		return errors.New("membership_exists")
	}
	var failure *apiError
	if errors.As(err, &failure) && failure.status == 404 {
		return nil
	}
	return err
}

// Pending skill versions stay symbolic during preview. Only a verified ID and
// version from this workspace may reach the environment template API.
func resolve(r *resource, st state, pending map[string]bool) (object, error) {
	fields := maps.Clone(r.Fields)
	if refs, ok := fields["skills"].([]any); ok {
		values := make([]any, 0, len(refs))
		for _, v := range refs {
			key := v.(string)
			if pending[key] {
				values = append(values, object{"pending": key})
				continue
			}
			dep, ok := st.Resources[key]
			if !ok || dep.Kind != "skill" || !pinnedVersion.MatchString(dep.Version) || !token.MatchString(dep.ID) {
				return nil, badReference
			}
			values = append(values, object{"type": "skill_reference", "skill_id": dep.ID, "version": dep.Version})
		}
		fields["skills"] = values
	}
	return fields, nil
}

func diff(op operation, old record, current, fields object) operation {
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		v := fields[k]
		if current != nil {
			got, present := current[k]
			if !present {
				return op.block("unsupported_retrieval")
			}
			if digest(got) == digest(v) {
				continue
			}
		}
		if v == nil || clearable(op.Kind, k) && digest(v) == digest(kinds[op.Kind].fields[k]) {
			op.Clear = append(op.Clear, k)
		} else {
			op.Set = append(op.Set, k)
		}
	}
	for _, k := range old.Fields {
		if _, ok := fields[k]; ok {
			continue
		}
		if !clearable(op.Kind, k) {
			return op.block("cannot_clear_field")
		}
		got, ok := current[k]
		if !ok {
			return op.block("unsupported_retrieval")
		}
		if digest(got) != digest(kinds[op.Kind].fields[k]) {
			op.Clear = append(op.Clear, k)
		}
	}
	slices.Sort(op.Clear)
	if current != nil {
		if len(op.Set) > 0 {
			op.Action = "update"
		} else if len(op.Clear) > 0 {
			op.Action = "clear"
		}
	}
	return op
}

// Metadata updates replace the entire object. Compare only keys we manage,
// then merge the rest from the freshly verified response before a write.
func managedView(current, fields object, old record) (object, error) {
	_, managing := fields["metadata"]
	if current == nil || (!managing && !slices.Contains(old.Fields, "metadata")) {
		return current, nil
	}
	remote, ok := current["metadata"].(object)
	if !ok {
		return nil, errResponse
	}
	local, _ := fields["metadata"].(object)
	owned := object{}
	for key, v := range remote {
		if _, ok := v.(string); !ok {
			return nil, errResponse
		}
		if _, ok := local[key]; ok || slices.Contains(old.Metadata, key) {
			owned[key] = v
		}
	}
	unowned := len(remote) - len(owned)
	if unowned+len(local) > 16 {
		return nil, badFields
	}
	view := maps.Clone(current)
	view["metadata"] = owned
	return view, nil
}

func preserveMetadata(current, body object, old record) error {
	local, ok := body["metadata"].(object)
	if !ok {
		return nil
	}
	if _, err := managedView(current, body, old); err != nil {
		return err
	}
	merged := maps.Clone(current["metadata"].(object))
	for _, k := range old.Metadata {
		delete(merged, k)
	}
	maps.Copy(merged, local)
	body["metadata"] = merged
	return nil
}
