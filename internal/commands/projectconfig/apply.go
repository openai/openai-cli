package projectconfig

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
)

var (
	errStale    = errors.New("The approved inputs, state or remote preconditions changed. Review a new plan.")
	errApproval = errors.New("Supply the exact approval SHA-256 from a ready plan with --confirm.")
	errUnknown  = errors.New("Write outcome unknown. Inspect the service before resuming. The CLI will not repeat this write automatically.")
	errVerify   = errors.New("The API did not confirm the reviewed change. Inspect the resource before resuming.")
)

type run struct {
	api    *api
	source *manifest
	plan   plan
	state  *state
	save   func(*state) error
}

func (x *run) apply(ctx context.Context, confirm string, resume bool, recovery string) error {
	p, st := x.plan, x.state
	if p.Version != 1 || p.Status != "ready" || p.Approval == "" || confirm != p.Approval || confirm != p.checksum() {
		return errApproval
	}
	if x.api.target != p.Target || st.Target != p.Target || x.source.fingerprint != p.Inputs {
		return errStale
	}
	if resume {
		if st.Plan != p.Approval || st.Next > len(p.Operations) || st.Pending == nil && recovery != "" {
			return errStale
		}
		// Recheck completed writes. Do not recreate them or silently repair drift.
		for _, op := range p.Operations[:st.Next] {
			if op.deletes() || op.Action == "retain" {
				continue
			}
			if err := x.checkRecord(ctx, op.Key); err != nil {
				return err
			}
		}
	} else {
		if recovery != "" || st.Pending != nil || p.Base != digest(st) {
			return errStale
		}
		// Never dispatch an operation just because a plan file contains it.
		current, err := buildPlan(ctx, x.source, x.api, *st, p.Options)
		if err != nil {
			return err
		}
		if current.Approval != p.Approval {
			return errStale
		}
		st.Plan, st.Next = p.Approval, 0
	}
	for st.Next < len(p.Operations) {
		if err := ctx.Err(); err != nil {
			return err
		}
		op := p.Operations[st.Next]
		if op.Action != "retain" {
			if err := x.step(ctx, op, recovery); err != nil {
				return err
			}
		}
		st.Pending = nil
		st.Next++
		// A later pending marker also commits earlier read-only steps.
		if st.Next == len(p.Operations) || op.Action != "unchanged" && op.Action != "retain" {
			if err := x.save(st); err != nil {
				return err
			}
		}
		recovery = ""
	}
	return ctx.Err()
}

func (x *run) checkRecord(ctx context.Context, key string) error {
	rec, ok := x.state.Resources[key]
	if !ok {
		return errStale
	}
	got, err := x.api.get(ctx, rec.Kind, rec.Project, rec.ID)
	if err != nil {
		return err
	}
	if digest(got) != rec.Remote {
		return errStale
	}
	return nil
}

func (x *run) step(ctx context.Context, op operation, recovery string) error {
	st := x.state
	r := x.source.Resources[op.Key]
	var fields, body object
	var err error
	if !op.deletes() {
		if r == nil || r.Kind != op.Kind {
			return errStale
		}
		for _, key := range op.Depends {
			if err := x.checkRecord(ctx, key); err != nil {
				return err
			}
		}
		if op.ProjectRef != "" {
			ref := st.Resources[op.ProjectRef]
			if ref.Kind != "project" || ref.ID == "" || op.Project != "" && op.Project != ref.ID {
				return errStale
			}
			op.Project = ref.ID
		}
		fields, err = resolve(r, *st, nil)
		if err != nil {
			return err
		}
		body = object{}
		if op.Kind != "skill" {
			for _, name := range op.Set {
				body[name] = fields[name]
			}
			for _, name := range op.Clear {
				body[name] = kinds[op.Kind].fields[name]
			}
		}
	}
	if st.Pending != nil {
		if st.Pending.Key != op.Key {
			return errStale
		}
		if recovery == "no-write" && !st.Pending.Accepted {
			// The operator independently verified a lost request never committed.
			st.Pending = nil
		} else {
			return x.finish(ctx, op, r, fields, recovery)
		}
	}
	if op.Before != "" {
		current, err := x.api.get(ctx, op.Kind, op.Project, op.ID)
		if err != nil {
			return err
		}
		if digest(current) != op.Before {
			return errStale
		}
		if op.Action == "unchanged" {
			return x.remember(op, r, current, fields, op.ID, op.Version, false)
		}
		if err := preserveMetadata(current, body, st.Resources[op.Key]); err != nil {
			return err
		}
	} else if op.Kind == "project-user" {
		if err := absentUser(ctx, x.api, op.Project, op.ID); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// A durable marker must precede even the first byte of the write.
	st.Pending = &attempt{Key: op.Key, ID: op.ID}
	if err := x.save(st); err != nil {
		return err
	}
	err = x.mutate(ctx, op, r, body)
	if err != nil {
		var failure *apiError
		if errors.As(err, &failure) && (!failure.sent || rejected(failure.status)) {
			st.Pending = nil
			return errors.Join(err, x.save(st))
		}
		return errors.Join(errUnknown, err, ctx.Err())
	}
	st.Pending.Accepted = true
	if err := x.save(st); err != nil {
		return errors.Join(errUnknown, err)
	}
	return x.finish(ctx, op, r, fields, "")
}

func rejected(status int) bool {
	switch status {
	case 400, 401, 403, 404, 405, 409, 412, 413, 415, 422, 429:
		return true
	}
	return false
}

func (x *run) mutate(ctx context.Context, op operation, r *resource, body object) error {
	id := op.ID
	if op.Action == "create" {
		id = ""
	}
	route, err := routeFor(op.Kind, op.Project, id)
	if err != nil {
		return err
	}
	method := http.MethodPost
	var files map[string][]byte
	switch {
	case op.Action == "archive":
		route += "/archive"
		body = nil
	case op.Action == "prune":
		method = http.MethodDelete
		body = nil
	case op.Kind == "skill":
		files = r.content
		if id != "" {
			route += "/versions"
		}
	case op.Kind == "vault" && id == "" && body["name"] == nil:
		// The create schema permits an omitted name. Only updates accept null.
		delete(body, "name")
	case op.Kind == "project-user" && id == "":
		body["user_id"] = op.ID
	}
	result, err := x.api.call(ctx, op.Kind, method, route, body, files)
	if err != nil {
		return err
	}
	gotID, _ := result["id"].(string)
	typ := kinds[op.Kind].object
	pending := x.state.Pending
	if op.Kind == "skill" && op.Action == "update" {
		version, _ := result["version"].(string)
		if result["object"] != "skill.version" || result["skill_id"] != id || !x.api.validVersion(version) || version == op.Version {
			return errResponse
		}
		pending.Version = version
		return nil
	}
	if !x.api.validID(gotID) || op.ID != "" && op.ID != gotID {
		return errResponse
	}
	if op.Action == "prune" {
		if result["object"] != typ+".deleted" || result["deleted"] != true {
			return errResponse
		}
		return nil
	}
	if result["object"] != typ || op.Action == "archive" && result["status"] != "archived" {
		return errResponse
	}
	if op.Kind == "project" && !strings.HasPrefix(gotID, "proj_") {
		return errResponse
	}
	pending.ID = gotID
	if op.Kind == "skill" {
		v, _ := result["default_version"].(string)
		if !x.api.validVersion(v) || result["latest_version"] != v {
			return errResponse
		}
		pending.Version = v
	}
	return nil
}

// A lost response is never a reason to replay a POST. Explicit recovery must
// identify a matching resource. Unproven creations cannot later be pruned.
func (x *run) finish(ctx context.Context, op operation, r *resource, fields object, recovery string) error {
	p := x.state.Pending
	if op.deletes() {
		if !p.Accepted {
			if recovery != "removed" {
				return errUnknown
			}
			_, err := x.api.get(ctx, op.Kind, op.Project, op.ID)
			var failure *apiError
			missing := errors.As(err, &failure) && failure.status == 404
			if op.Action == "archive" && !errors.Is(err, errArchived) || op.Action == "prune" && !missing {
				return errUnknown
			}
		}
		delete(x.state.Resources, op.Key)
		return nil
	}
	version := p.Version
	if !p.Accepted {
		if op.Kind == "skill" {
			var ok bool
			recovery, version, ok = strings.Cut(recovery, "@")
			if !ok || !x.api.validVersion(version) || version == op.Version {
				return errUnknown
			}
		}
		if !x.api.validID(recovery) || p.ID != "" && recovery != p.ID {
			return errUnknown
		}
		p.ID = recovery
	}
	current, err := x.api.get(ctx, op.Kind, op.Project, p.ID)
	if err != nil {
		return err
	}
	if op.Kind == "skill" {
		if !x.api.validVersion(version) {
			return errVerify
		}
		if !p.Accepted {
			content, err := x.api.send(ctx, &x.api.project, http.MethodGet, "skills/"+p.ID+"/versions/"+version+"/content", nil)
			if err != nil {
				return err
			}
			defer content.Close()
			if !sameSkill(content, r.content) {
				return errVerify
			}
		}
		if current["default_version"] != version || current["latest_version"] != version {
			return errVerify
		}
	}
	return x.remember(op, r, current, fields, p.ID, version, !p.Accepted && op.Action == "create")
}

func (x *run) remember(op operation, r *resource, current, fields object, id, version string, protected bool) error {
	for key, other := range x.state.Resources {
		if key != op.Key && other.Kind == op.Kind && other.ID == id && other.Project == op.Project {
			return errState
		}
	}
	view, err := managedView(current, fields, x.state.Resources[op.Key])
	if err != nil {
		return err
	}
	for key, v := range fields {
		got, ok := view[key]
		if !ok || digest(got) != digest(v) {
			return errVerify
		}
	}
	for _, key := range op.Clear {
		got, ok := view[key]
		if !ok || digest(got) != digest(kinds[op.Kind].fields[key]) {
			return errVerify
		}
	}
	metadata, _ := r.Fields["metadata"].(object)
	x.state.Resources[op.Key] = record{
		Kind: op.Kind, ID: id, Project: op.Project, Ownership: op.Ownership, Origin: r.origin, Version: version,
		Local: r.digest, Remote: digest(current), Fields: slices.Sorted(maps.Keys(r.Fields)),
		Metadata: slices.Sorted(maps.Keys(metadata)), Depends: op.Depends,
		Protected: protected || x.state.Resources[op.Key].Protected,
	}
	return nil
}
