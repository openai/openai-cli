package app

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/openai/openai-cli/internal/commands"
	"github.com/openai/openai-cli/internal/readable"
	"github.com/openai/openai-cli/internal/requestflag"
	"github.com/tidwall/gjson"
	"github.com/urfave/cli/v3"
)

type destructiveTarget struct {
	Verb, Past, Target  string
	ID, IDField         string
	Void, KeepResult    bool
	receipt, objectType string
	scope               map[string]string
	CertificateIDs      []string
}

type destructiveAction struct {
	verb, subject, receipt, objectType string
}

const adminResource = "admin:organization:"

// Use the generated resource name so nested commands, colon aliases and project
// shortcuts share one policy. Every $operand is a resolved CLI path argument.
// The first operand identifies the affected object; the rest establish scope.
var destructiveActions = map[string]destructiveAction{
	"skills/delete":                                      {"Delete", "skill $skill-id", "", "skill.deleted"},
	"skills:versions/delete":                             {"Delete", "version $version of skill $skill-id", "version", "skill.version.deleted"},
	"files/delete":                                       {"Delete", "file $file-id", "", "file"},
	"audio:voices/delete":                                {"Delete", "voice $voice-id", "", "audio.voice.deleted"},
	"audio:voice-consents/delete":                        {"Delete", "voice consent $consent-id", "", "audio.voice_consent"},
	"batches/cancel":                                     {"Cancel", "batch $batch-id", "cancelled", "batch"},
	"uploads/cancel":                                     {"Cancel", "upload $upload-id", "cancelled", "upload"},
	"chat:completions/delete":                            {"Delete", "chat completion $completion-id", "", "chat.completion.deleted"},
	"containers/delete":                                  {"Delete", "container $container-id", "void", ""},
	"containers:files/delete":                            {"Delete", "file $file-id in container $container-id", "void", ""},
	"conversations/delete":                               {"Delete", "conversation $conversation-id", "", "conversation.deleted"},
	"conversations:items/delete":                         {"Delete", "item $item-id in conversation $conversation-id", "conversation", "conversation"},
	"responses/delete":                                   {"Delete", "response $response-id", "void", ""},
	"responses/cancel":                                   {"Cancel", "response $response-id", "cancelled", "response"},
	"beta:responses/delete":                              {"Delete", "response $response-id", "void", ""},
	"beta:responses/cancel":                              {"Cancel", "response $response-id", "cancelled", "response"},
	"beta:assistants/delete":                             {"Delete", "assistant $assistant-id", "", "assistant.deleted"},
	"beta:threads/delete":                                {"Delete", "thread $thread-id", "", "thread.deleted"},
	"beta:threads:messages/delete":                       {"Delete", "message $message-id in thread $thread-id", "", "thread.message.deleted"},
	"beta:threads:runs/cancel":                           {"Cancel", "run $run-id in thread $thread-id", "cancelled", "thread.run"},
	"beta:chatkit:sessions/cancel":                       {"Cancel", "ChatKit session $session-id", "cancelled", "chatkit.session"},
	"beta:chatkit:threads/delete":                        {"Delete", "ChatKit thread $thread-id", "", "chatkit.thread.deleted"},
	"live:sessions/hangup":                               {"End", "live call $session-id", "void", ""},
	"live:sessions/reject":                               {"Reject", "incoming live call $session-id", "void", ""},
	"realtime:calls/hangup":                              {"End", "realtime call $call-id", "void", ""},
	"realtime:calls/reject":                              {"Reject", "incoming realtime call $call-id", "void", ""},
	"vector-stores/delete":                               {"Delete", "vector store $vector-store-id", "", "vector_store.deleted"},
	"vector-stores:files/delete":                         {"Remove", "file $file-id from vector store $vector-store-id", "", "vector_store.file.deleted"},
	"vector-stores:file-batches/cancel":                  {"Cancel", "file batch $batch-id in vector store $vector-store-id", "cancelled", "vector_store.files_batch"},
	"videos/delete":                                      {"Delete", "video $video-id", "", "video.deleted"},
	"webhooks/delete":                                    {"Delete", "webhook endpoint $webhook-endpoint-id", "", "webhook_endpoint.deleted"},
	"webhooks/rotate-secret":                             {"Rotate", "signing secret for webhook endpoint $webhook-endpoint-id", "rotation", ""},
	adminResource + "admin-api-keys/delete":              {"Revoke", "admin API key $key-id", "", "organization.admin_api_key.deleted"},
	adminResource + "certificates/delete":                {"Delete", "organization certificate $certificate-id", "certificate.deleted", ""},
	adminResource + "certificates/deactivate":            {"Deactivate", "organization certificates $certificate_ids", "certificates", ""},
	adminResource + "external-keys/delete":               {"Delete", "external key configuration $external-key-id", "external key", ""},
	adminResource + "external-storage/delete":            {"Disconnect", "external storage configuration $external-storage-id", "", "organization.external_storage.deleted"},
	adminResource + "groups/delete":                      {"Delete", "organization group $group-id", "", "group.deleted"},
	adminResource + "groups:roles/delete":                {"Remove", "role $role-id from group $group-id", "group.role.deleted", ""},
	adminResource + "groups:users/delete":                {"Remove", "user $user-id from group $group-id", "group.user.deleted", ""},
	adminResource + "health:alert-rules/delete":          {"Delete", "organization health alert rule $alert-rule-id", "", "health.alert_rule.deleted"},
	adminResource + "invites/delete":                     {"Delete", "organization invite $invite-id", "", "organization.invite.deleted"},
	adminResource + "projects/archive":                   {"Archive", "project $project-id", "archived", "organization.project"},
	adminResource + "projects:api-keys/delete":           {"Revoke", "API key $api-key-id in project $project-id", "", "organization.project.api_key.deleted"},
	adminResource + "projects:certificates/deactivate":   {"Deactivate", "certificates $certificate_ids in project $project-id", "certificates", ""},
	adminResource + "projects:groups/delete":             {"Remove", "group $group-id from project $project-id", "project.group.deleted", ""},
	adminResource + "projects:groups:roles/delete":       {"Remove", "role $role-id from group $group-id in project $project-id", "group.role.deleted", ""},
	adminResource + "projects:health:alert-rules/delete": {"Delete", "health alert rule $alert-rule-id in project $project-id", "", "health.alert_rule.deleted"},
	adminResource + "projects:model-permissions/delete":  {"Delete", "model permissions for project $project-id", "project.model_permissions.deleted", ""},
	adminResource + "projects:roles/delete":              {"Delete", "role $role-id in project $project-id", "", "role.deleted"},
	adminResource + "projects:service-accounts/delete":   {"Delete", "service account $service-account-id in project $project-id", "", "organization.project.service_account.deleted"},
	adminResource + "projects:spend-alerts/delete":       {"Delete", "spend alert $alert-id in project $project-id", "", "project.spend_alert.deleted"},
	adminResource + "projects:spend-limit/delete":        {"Delete", "hard spend limit for project $project-id", "project.spend_limit.deleted", ""},
	adminResource + "projects:users/delete":              {"Remove", "user $user-id from project $project-id", "", "organization.project.user.deleted"},
	adminResource + "projects:users:roles/delete":        {"Remove", "role $role-id from user $user-id in project $project-id", "user.role.deleted", ""},
	adminResource + "roles/delete":                       {"Delete", "organization role $role-id", "", "role.deleted"},
	adminResource + "spend-alerts/delete":                {"Delete", "organization spend alert $alert-id", "", "organization.spend_alert.deleted"},
	adminResource + "spend-limit/delete":                 {"Delete", "the organization's hard spend limit", "organization.spend_limit.deleted", ""},
	adminResource + "users/delete":                       {"Remove", "user $user-id from the organization", "", "organization.user.deleted"},
	adminResource + "users:roles/delete":                 {"Remove", "role $role-id from user $user-id in the organization", "user.role.deleted", ""},
}

var destructivePast = map[string]string{
	"Archive": "Archived", "Cancel": "Canceled", "Deactivate": "Deactivated", "Delete": "Deleted",
	"Disconnect": "Disconnected", "End": "Ended", "Reject": "Rejected", "Remove": "Removed",
	"Revoke": "Revoked", "Rotate": "Rotated",
}

func isDestructiveCommand(cmd *cli.Command) bool {
	switch cmd.Name {
	case "delete", "cancel", "revoke", "archive", "deactivate", "reject", "hangup", "rotate-secret":
		return true
	}
	return false
}

func lookupDestructiveTarget(cmd *cli.Command, req *http.Request) (destructiveTarget, error) {
	if !isDestructiveCommand(cmd) || (req.Method != http.MethodDelete && req.Method != http.MethodPost) {
		return destructiveTarget{}, nil
	}
	resource := commands.ResourceName(cmd)
	action, ok := destructiveActions[resource+"/"+cmd.Name]
	if !ok {
		return destructiveTarget{}, errors.New("cannot identify the target of this destructive action")
	}
	target := destructiveTarget{
		Verb: action.verb, Past: destructivePast[action.verb], IDField: "id", receipt: action.receipt, objectType: action.objectType,
		Void: action.receipt == "void", KeepResult: action.receipt == "rotation" || action.receipt == "certificates",
	}
	words := strings.Fields(action.subject)
	for i, word := range words {
		name, parameter := strings.CutPrefix(word, "$")
		if !parameter {
			continue
		}
		if name == "certificate_ids" {
			var err error
			target.CertificateIDs, err = certificatesToDeactivate(req)
			if err != nil {
				return destructiveTarget{}, err
			}
			labels := make([]string, len(target.CertificateIDs))
			for n, id := range target.CertificateIDs {
				labels[n] = displayDestructiveID(id)
			}
			words[i] = strings.Join(labels, ", ")
			continue
		}
		value, _ := cmd.Value(name).(string)
		if value == "" {
			return destructiveTarget{}, fmt.Errorf("cannot identify the target without --%s", name)
		}
		words[i] = displayDestructiveID(value)
		if target.ID == "" && len(target.CertificateIDs) == 0 {
			target.ID = value
		}
		if strings.HasSuffix(name, "-id") {
			if target.scope == nil {
				target.scope = make(map[string]string)
			}
			target.scope[strings.ReplaceAll(name, "-", "_")] = value
		}
	}
	target.Target = strings.Join(words, " ")
	switch action.receipt {
	case "version":
		target.IDField = "version"
	case "organization.spend_limit.deleted":
		if orgID := req.Header.Get("OpenAI-Organization"); orgID != "" {
			target.Target = "hard spend limit for organization " + displayDestructiveID(orgID)
		}
	case "conversation":
		// The API returns the updated parent conversation.
		target.ID, _ = cmd.Value("conversation-id").(string)
	}
	return target, nil
}

// Quote unusual identifiers so punctuation, whitespace, and escape sequences
// cannot change where one target ends and the next begins.
func displayDestructiveID(id string) string {
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-.:/", r)) {
			return readable.InlineText(strconv.Quote(id))
		}
	}
	return id
}

func certificatesToDeactivate(req *http.Request) ([]string, error) {
	// Read the SDK's replayable JSON bytes; --data can override named flags.
	// Leave the outgoing body and any piped command input untouched.
	invalid := errors.New("cannot identify certificates to deactivate")
	if req.GetBody == nil {
		return nil, invalid
	}
	body, err := req.GetBody()
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	fields, err := requestflag.UnmarshalRequestObject(data)
	if err != nil {
		return nil, invalid
	}
	values, _ := fields["certificate_ids"].([]any)
	if len(values) == 0 {
		return nil, invalid
	}
	ids := make([]string, len(values))
	for i, value := range values {
		id, ok := value.(string)
		if !ok || id == "" {
			return nil, invalid
		}
		ids[i] = id
	}
	return ids, nil
}

// Named target and parent IDs can be absent from receipts, but must match when present.
func (target destructiveTarget) matchesScope(value gjson.Result) bool {
	for field, expected := range target.scope {
		if parent := value.Get(field); parent.Exists() && (parent.Type != gjson.String || parent.Str != expected) {
			return false
		}
	}
	return true
}

func (target destructiveTarget) matchesResponse(value gjson.Result) bool {
	if !value.IsObject() || !gjson.Valid(value.Raw) || limitsUniqueObject(value) != nil {
		return false
	}
	if value.Get("error").Type != gjson.Null || value.Get("last_error").Type != gjson.Null || !target.matchesScope(value) {
		return false
	}
	if target.ID != "" {
		if id := value.Get(target.IDField); id.Exists() && (id.Type != gjson.String || id.Str != target.ID) {
			return false
		}
	}
	object := value.Get("object")
	return target.objectType == "" || !object.Exists() || object.Type == gjson.String && object.Str == target.objectType
}

// Some organization endpoints acknowledge removals without returning an ID.
func (target destructiveTarget) completed(value gjson.Result) bool {
	status := value.Get("status")
	if status.Exists() && (status.Type != gjson.String || status.Str == "" || status.Str != target.receipt && status.Str != "deleted") {
		return false
	}
	deleted := value.Get("deleted")
	if deleted.Exists() && deleted.Type != gjson.True {
		return false
	}
	id := value.Get(target.IDField)
	sameID := target.ID != "" && id.Type == gjson.String && id.Str == target.ID
	switch target.receipt {
	case "":
		return sameID && deleted.Type == gjson.True
	case "version":
		versionID := value.Get("id")
		return sameID && deleted.Type == gjson.True && versionID.Type == gjson.String && versionID.Str != ""
	case "archived":
		return sameID && value.Get("status").Str == "archived"
	case "cancelled":
		return sameID && value.Get("status").Str == "cancelled"
	case "certificate.deleted":
		return sameID && value.Get("object").Str == "certificate.deleted"
	case "conversation":
		return sameID && value.Get("object").Str == "conversation"
	case "external key":
		// This API returns the removed configuration without a deleted flag.
		return sameID && value.Get("type").Type == gjson.String && value.Get("object").Type == gjson.String
	case "void", "rotation", "certificates":
		return false
	default:
		return deleted.Type == gjson.True && value.Get("object").Str == target.receipt && (!id.Exists() || sameID)
	}
}
