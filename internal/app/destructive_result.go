package app

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/openai/openai-cli/internal/jsonview"
	clioutput "github.com/openai/openai-cli/internal/output"
	"github.com/openai/openai-cli/internal/output/transform"
	"github.com/tidwall/gjson"
)

func destructiveText(opts ShowJSONOpts) bool {
	return !opts.RawOutput && opts.Transform == "" && resolvedOutputFormat(opts) == "text"
}

func showDestructiveResult(value gjson.Result, opts ShowJSONOpts) (bool, error) {
	state, _ := opts.Context.Value(destructiveActionKey{}).(*destructiveInvocation)
	if state == nil || state.target.Verb == "" || state.target.KeepResult || !destructiveText(opts) {
		return false, nil
	}
	if state.target.Verb == "Clear" && value.Get("cleared").Type == gjson.True {
		return true, writeDestructiveLine("Cleared local audio history.", opts)
	}
	if opts.OutputKind != OutputResponse {
		return false, nil
	}
	return true, state.writeResult(value, opts)
}

func (state *destructiveInvocation) writeResult(value gjson.Result, opts ShowJSONOpts) error {
	target := state.target
	action := strings.ToLower(target.Verb) + " " + target.Target
	var message string
	switch {
	case value.Exists() && !target.matchesResponse(value):
		message = "The API did not confirm the request to " + action + "."
	case state.status == http.StatusAccepted:
		message = "Request accepted to " + action + "."
	case state.status != http.StatusOK && state.status != http.StatusNoContent:
		message = "The API did not confirm the request to " + action + "."
	case value.Get(target.IDField).Str == target.ID && target.ID != "" &&
		(value.Get("status").Str == "queued" || value.Get("status").Str == "pending" || value.Get("status").Str == "in_progress"):
		message = "Request pending to " + action + "."
	case target.Verb == "Cancel" && value.Get("id").Str == target.ID && value.Get("status").Str == "cancelling":
		message = "Cancellation requested for " + target.Target + "."
	case target.completed(value) || target.Void && (state.status == http.StatusNoContent || state.empty):
		message = target.Past + " " + target.Target + "."
// Void SDK calls close unclaimed response bodies without reading them.
	case target.Void && !value.Exists() && state.status == http.StatusOK && !state.empty:
		message = "The API returned HTTP 200 for " + action + ", but the CLI did not inspect the response body. Check the target before retrying."
	default:
		message = "The API did not confirm the request to " + action + "."
	}
	return writeDestructiveLine(message, opts)
}

func writeDestructiveLine(message string, opts ShowJSONOpts) error {
	opts.setDefaults()
	_, err := fmt.Fprintln(clioutput.Writer{Context: opts.Context, Sink: opts.Stdout}, message)
	return err
}

// Certificate deactivation returns a list. Match every requested ID before summarizing the batch.
// An explicit item limit retains the existing per-item output and its truncation behavior.
func showCertificateDeactivation[T any](source jsonview.Iterator[T], maximum int64, opts ShowJSONOpts) (bool, error) {
	state, _ := opts.Context.Value(destructiveActionKey{}).(*destructiveInvocation)
	if state == nil || len(state.target.CertificateIDs) == 0 || maximum >= 0 || !destructiveText(opts) {
		return false, nil
	}
	expectedObject := "organization.certificate"
	if opts.Operation == "(resource) admin.organization.projects.certificates > (method) deactivate" {
		expectedObject = "organization.project.certificate"
	}
	remaining := make(map[string]bool, len(state.target.CertificateIDs))
	for _, id := range state.target.CertificateIDs {
		remaining[id] = true
	}
	iter := clioutput.NewIterator(source, clioutput.IteratorOptions{Context: opts.Context, Transform: transform.Identity, Limit: -1})
	valid := true
	for iter.Next() {
		item := iter.Current().Result
		id := item.Get("id").Str
		if !remaining[id] || !state.target.matchesScope(item) || item.Get("active").Type != gjson.False || item.Get("object").Str != expectedObject ||
			!gjson.Valid(item.Raw) || limitsUniqueObject(item) != nil || item.Get("error").Type != gjson.Null {
			valid = false
		}
		delete(remaining, id)
	}
	if err := iter.Err(); err != nil {
		return true, err
	}
	if state.status == http.StatusOK && valid && len(remaining) == 0 {
		return true, writeDestructiveLine("Deactivated "+state.target.Target+".", opts)
	}
	return true, state.writeResult(gjson.Result{}, opts)
}
