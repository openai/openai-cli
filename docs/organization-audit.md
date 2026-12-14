# Organization audit

Run `openai org audit` or `openai admin audit` to find project API keys whose owners lack project access.
Both commands only read data. They never delete keys, change access or configure alerts.
The audit rejects headers that override the HTTP method or request route.
Use an organization Admin API key with read access to the selected endpoints.
For setup instructions, run `openai help setup admin`.

```sh
openai admin audit
openai admin audit --format json
openai admin audit --project-id proj_example --format json
```

The audit reads every available page of non-archived projects.
With `--project-id`, the audit reads the selected project's API keys without listing organization projects.
For each visible project, it requests keys with `owner_project_access=inactive`.
The audit requires the API to mark each finding's owner access as inactive.
The report includes expired keys if the API returns them.
Each finding shows the project ID and key ID.
Review the key and its owner before deciding whether to revoke it.
Inspect the project inventory with this command.

```sh
openai admin projects api-keys list --project-id proj_example --owner-project-access inactive
```

The Admin API controls visibility and classifies owner access.
The default check cannot establish key validity or last use.
An audit with no findings means the API returned no matching keys in the pages read.

## Review a project

This example combines all checks. Replace the example IDs and choose a cutoff date for your review.
Supply an Admin API key through `OPENAI_ADMIN_KEY` and a separate project API key through `OPENAI_API_KEY` for storage.

```sh
openai org audit --organization org_example --project-id proj_example \
  --empty-projects --organization-alerts --unused-before 2025-01-01 \
  --allowed-owner user_example --include-inherited \
  --review-permission api.organization.projects.api_keys.write
```

Text output shows coverage and tells you how the request selected the organization.
An implicit selection uses the credential's organization. Run `openai auth status` to inspect your local defaults.
The audit omits the organization ID. Use `--project-id` to narrow the audit, even with an active profile.

The report suggests read-only commands for findings and incomplete checks. It shows one example per command.
If the CLI cannot reproduce the request context privately, it prints subcommands.
Run those subcommands with the same executable, profile, credentials and connection options.

## Check coverage in scripts

`--format json` returns one object with `findings`, `unknown`, and project counts. It omits command suggestions.
`project_list_checked` marks successful completion of project pagination.
`projects_visible` counts distinct project IDs accepted from the pages read.
Both fields apply to organization scans. A selected-project report uses `selected_project` for `scope` and gives the target `project_id`.
`projects_checked` counts projects whose inactive-owner key list completed. Other checks can still fail.
`unknown` entries identify incomplete checks and include the HTTP status when available.
The audit preserves findings from successful pages when a later read fails.
Exit status 1 indicates incomplete coverage. Findings alone return status 0.
An authentication or request configuration error can occur before the report starts.

## Check project configuration

`openai org audit --health` also checks project access assignments and project spend alerts.

```sh
openai org audit --health --project-id proj_example --format json
```

The `health` array records `present`, `missing`, or `unknown` for each check.
One visible user, group, or service account confirms a project access assignment.
A missing assignment means all three lists returned empty for the calling Admin key.
The spend alert check covers alerts directly attached to the project.
By itself, `--health` skips organization alerts, storage and role permission checks.
Permission failures and incomplete responses leave unresolved checks unknown and return exit status 1.
The JSON field `organization_context` records the selection for health checks and organization alert checks.

### Find projects without visible resources

```sh
openai org audit --project-id proj_example --empty-projects --format json
```

`--empty-projects` enables health checks and looks for project API keys, files and vector stores.
The CLI checks resources independently of membership. A project can have an owner and no visible resources.

Use `--project-id` to select the project that matches your project API key and configured project settings.
Without `--project-id`, the CLI checks each visible project. One project's key may lack access to other projects.
Supply a separate project API key through `OPENAI_API_KEY`. The CLI never uses the Admin API key for storage.
Remove any Authorization header override before checking storage.

The CLI requests one list entry each for files and vector stores per project.
It never downloads file contents and omits storage metadata from the report.
For keys, the CLI reuses the `--unused-before` inventory or requests one key with `owner_project_access=any` when necessary.
Both reads use the API's default key status filter.

In JSON, each `project_resources` entry includes `project_id`, `api_keys`, `files`, `vector_stores` and an overall `status`.

| Overall status | Evidence |
| --- | --- |
| `present` | The CLI confirmed at least one API key, file or vector store. |
| `missing` | All three lists returned complete, empty results. |
| `unknown` | The CLI found no resources and could not complete at least one check. |

Missing credentials, conflicting project settings or denied storage access leave affected storage checks `unknown`.
Inspect `project_files` and `project_vector_stores` in `unknown`. The CLI returns 1 for incomplete reads even when another resource confirms presence.
The separate `project_access_or_keys` check in `health` covers visible assignments and keys only.
These checks cannot establish past usage or whether you can safely archive a project.

For counts, run the [file and vector store inventory](resource-inventory.md).

```sh
openai inventory --project-id proj_example --only files,vector-stores
```

### Review project permissions

Use `--review-permission` to find visible project users and groups whose roles grant a specific permission.
The CLI checks predefined and custom project roles. It matches permission IDs exactly, including case.
Repeat the flag to review more permissions.

```sh
openai org audit --project-id proj_example \
  --review-permission api.organization.projects.api_keys.write \
  --review-permission api.organization.projects.api_keys.read --format json
```

This option enables health checks. The CLI lists project users and groups, then reads project roles for each one.
These requests can span multiple pages. Use `--project-id` to limit the review to one project.
The review does not expand group membership, inspect organization roles or calculate effective access.

Each `permission_findings` entry includes `project_id`, `principal_type`, `principal_id`, `role_id` and the matching `permission`.
An empty array means the CLI found no matches in the pages it read.
Check `unknown` for incomplete lists, including `project_user_permissions` and `project_group_permissions`.
The CLI keeps confirmed matches and returns exit status 1 for incomplete checks.

The API can list an organization owner but return HTTP 404 when the CLI requests their project roles.
This can happen when the owner inherits access without direct project membership.
The 404 leaves the permission check incomplete. It does not mean the user lacks access.

Use `org access explain` to check organization and project roles separately for a user or group.

```sh
openai org access explain --project proj_example --user-id user_example
openai org access explain --project proj_example --group-id group_example
```

### Check spend alerts

Use `--organization-alerts` to check for an organization spend alert once per audit.

```sh
openai org audit --health --organization-alerts --format json
```

The `organization_spend_alerts` field reports `present`, `missing`, or `unknown`.
An organization alert does not satisfy the project alert check.
Alerts send notifications. They do not enforce spend limits.
HTTP 405 and 501 indicate an unsupported read. HTTP 404 leaves the scope or endpoint availability uncertain.
These responses produce `unknown`. Only a complete empty list establishes a missing alert.
Use `--organization-alerts` alone to skip the project configuration checks.

### Compare key dates and project owners

```sh
openai org audit --project-id proj_example --unused-before 2025-01-01 --allowed-owner user_example --format json
```

Either option enables health checks.
The cutoff adds the same read-only key review as `org keys cleanup`.
Only a valid last-use timestamp before midnight UTC on the chosen date qualifies a key as a candidate.
Missing, null, zero or inconsistent timestamps leave last use unknown. They never qualify a key as a candidate.
An unknown timestamp alone does not indicate a failed inventory.
In `unknown`, `project_key_inventory` identifies an incomplete read across owner types. `project_api_keys` identifies the inactive-owner read.
Repeat `--allowed-owner` for each expected user ID.
The report flags users the project users endpoint lists as owners outside your list.
The `unexpected_owners` field keeps this project user comparison separate.

## Check organization owners and owner groups

Add `--include-inherited` to compare organization owners and members of owner groups against the same list.

```sh
openai org audit --organization org_example --project-id proj_example --allowed-owner user_example --include-inherited --format json
```

The CLI reads organization users and groups even when you select one project.
It checks organization group roles and each selected project's group roles.
The CLI checks only groups visible through these endpoints. It reads members only for confirmed owner groups.
It reuses each membership list across projects during the audit.

`additional_owner_assignments` lists user IDs outside your list, with the scope and applicable project and group IDs.
A user can appear once per source.
Organization ownership alone does not prove a project role.
The check uses predefined owner roles and ignores custom role names.
It does not calculate effective permissions or change access.

Use `--organization` to verify organization-specific role IDs.
If a check fails, review `unknown` before you rely on the results.
The CLI keeps confirmed assignments from successful pages and returns exit status 1 for incomplete checks.

## Review stale project keys

List candidates by recorded last use. The date means midnight UTC.

```sh
openai org keys cleanup --project-id proj_example --unused-before 2025-01-01
```

The preview lists candidate IDs and IDs with unknown last use.
The CLI skips keys with missing, zero, or inconsistent timestamps.
To inspect one key, add `--key-id`. Use `--format json` for scripts.

```sh
openai org keys cleanup --project-id proj_example --unused-before 2025-01-01 --key-id key_example --apply
```

This command requests terminal confirmation before deleting one key.
Scripts must also pass `--yes`.
The CLI reads the key again and stops if its creation or last-use timestamp changes.
The API has no conditional delete. A key can receive traffic between the final read and deletion.
The check uses the API's recorded last use. Recent traffic may not appear yet.
If the CLI cannot verify a deletion, inspect the selected key before making another request.

## Review organization Admin keys

Select an exact organization for both preview and deletion.

```sh
openai admin admin-api-keys cleanup --organization org_example --unused-before 2025-01-01 --format json
```

Choose one candidate from the preview.
Use its exact ID in the confirmation command.

```sh
openai admin admin-api-keys cleanup --organization org_example --unused-before 2025-01-01 --key-id admin_key_example --apply
```

The same timestamp and confirmation rules apply to Admin keys.
`OPENAI_ORG_ID` can supply the organization ID.
The CLI checks the outgoing organization header before each request.
An organization header can also select the organization.
Conflicting organization selections stop cleanup before the CLI sends a request.
Both key reviews include the organization ID when the request explicitly selects one.
A project review without an organization ID uses the Admin credential's organization.
