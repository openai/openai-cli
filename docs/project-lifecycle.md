# Create, rename, and archive projects

These commands manage projects in your organization through the Admin API.
Use an admin API key with permission for the operation.
Configure `OPENAI_ADMIN_KEY` through your existing secure environment or credential setup.
Use `openai help setup admin` for credential guidance without sending an API request.

## Find a project

List projects and use the returned ID to inspect one:

```sh
openai projects list --max-items 3
openai projects retrieve --project-id proj_example
```

Replace `proj_example` with an ID from the list. In a terminal, the table shows the
project name, status, and full ID. When a row has unfamiliar data or its ID cannot
fit, the CLI shows labeled records. The interactive detail view shows the name,
full ID, status, UTC dates, and residency on separate labeled lines.
Use `--format json` for the original API fields.

## Set up project access

Run `openai projects setup` in a terminal to create a project for an existing organization member.
The command shows the target and role before asking for confirmation.

Preview a new project, an invitation, and a group grant with synthetic values:

```sh
openai --organization org_example projects setup --name Reports \
  --residency EU_STORAGE_PROCESSING --email alex@example.com --invite \
  --group-id group_example --group-role-id role_example --dry-run
```

Replace `--dry-run` with `--yes` to apply the steps.
The preview works offline. The organization must support the requested residency.
The invitation grants organization reader and requests the selected project role.
The recipient must accept before receiving access. Omit `--invite` for an existing organization member.
Use `--role owner` only when the teammate needs project ownership. The default project role is `member`.
The group grant requires permission to read the requested project role and grant it to the group.
A fresh read verifies the member, invitation, or group role and the receipt includes the project ID.
Use `--format json` for scripting.

After an interruption, inspect the returned project ID. If the create response was lost, find the project with `openai projects list`.
Resume with that exact project instead of creating another:

```sh
openai --organization org_example projects setup --project-id proj_example \
  --email alex@example.com --invite --group-id group_example \
  --group-role-id role_example --yes --format json
```

Setup checks existing assignments before writing. It keeps a matching pending invitation.
After acceptance, it verifies the assigned project role before continuing with group access.
By default, resuming with `--invite` checks the invitation or membership without sending another invitation.

If setup stopped before sending the invitation, resume with `--send-first-invite`.
For example, setup can create the project and then fail to resolve the group role.
After correcting that role, use the existing project ID:

```sh
openai --organization org_example projects setup --project-id proj_example \
  --email alex@example.com --invite --send-first-invite --group-id group_example \
  --group-role-id role_example --yes
```

The command checks organization membership and invitation history for the recipient and project before sending.
If the send outcome is uncertain, omit `--send-first-invite` on subsequent runs.
An empty invitation list alone cannot establish whether the API received the send.
Check `openai admin invites list` and `openai projects users list --project-id proj_example`.

## Create and inspect a project

Create a project with a name:

```sh
openai admin projects create --name "Example application"
```

The CLI does not automatically retry project creation after a failed request.
The API can create a project even if the response never arrives.
Run `openai projects list --max-items -1` before trying again. If you identify the new project, resume setup with its ID.

Use the returned project ID to inspect its current state:

```sh
openai admin projects retrieve --project-id proj_example
```

Replace `proj_example` with the complete returned ID in subsequent examples.
Use returned IDs, names, and status values when checking the result.
A command's requested name or target ID does not substitute for the returned project state.

## Choose residency when creating a project

Request an available residency configuration explicitly:

```sh
openai admin projects create --name "Example US application" --residency US_STORAGE_PROCESSING
```

Your organization must have access to the requested configuration.
The accepted configurations appear in `openai admin projects create --help`.
Omitting `--residency` leaves the selection to the API. Do not assume a region from omission.
Inspect the returned `residency` when the API supplies it.

Regional storage and regional processing have different support requirements.
Consult [data residency controls](https://developers.openai.com/api/docs/guides/your-data#data-residency-controls) before choosing a configuration.
Command help lists accepted values; it does not establish your organization's access.

The existing `--geography` option is deprecated and remains available for compatibility.
Use `--residency` for new project configuration. Do not supply both options when creating a project.
The project update API does not expose `residency` as an update field.
See the [create](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/projects/methods/create)
and [update](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/projects/methods/update) references for supported fields.

## Rename a project

Update the name using its project ID:

```sh
openai admin projects update --project-id proj_example --name "Renamed application"
```

Check the returned name and status.
Use `retrieve` when you need a later read of the current project state.

## Archive a project

Check `openai admin projects archive --help` for `--dry-run` first.
CLI v1.63.1 cannot preview an archive. If the flag is unavailable, stop.
On supported versions, preview the project ID offline without an Admin key.

```sh
openai admin projects archive --project-id proj_example --dry-run
```

Remove `--dry-run` when you intend to archive this project.
Pipes and CI can apply the change without prompting.
Archived projects cannot be used or updated.
Archive does not delete the project. Do not treat archive as confirmation that project data was erased.
See the [archive reference](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/projects/methods/archive).

List projects, including archived projects:

```sh
openai admin projects list --include-archived=true
```

The default list excludes archived projects.
`--limit` controls each API page; its default is 20 and its supported range is 1–100.
`--max-items` controls the total number of displayed items. The default is unlimited; `-1` selects unlimited explicitly.
`--after` sets the initial pagination cursor.

## Preserve request context

`--project-id` selects the project resource for retrieve, update, and archive.
The global `--project` option sets request context. It does not replace `--project-id`.
`--organization` sets organization request context.
These settings do not prove the authenticated organization's identity.
Project responses contain a project ID, but no organization ID.

For example, inspect a target project with an explicit organization setting:

```sh
openai --organization org_example admin projects retrieve --project-id proj_example
```

Keep the same credentials, organization, base URL, and custom headers during follow-up reads.
Explicit `--admin-api-key`, `--organization`, `--project`, `--base-url`, and `--header` options remain available.
Prefer environment-based credentials to avoid exposing secrets in process arguments or shell history.
`--admin-api-key` overrides `OPENAI_ADMIN_KEY`; `--organization` and `--project` override their corresponding environment settings.
Custom headers can override matching request headers. Review [request header behavior](cli-reference.md#request-headers) when using overrides.

## Use explicit output formats in scripts

Select JSON when a script consumes project metadata:

```sh
openai admin projects retrieve --project-id proj_example --format json > project.json
```

Select one field with the existing transform option:

```sh
openai admin projects retrieve --project-id proj_example --transform id --raw-output
```

Readable output remains the default, including in pipes.
Explicit JSON, JSONL, YAML, raw output, and transforms retain their selected output behavior.
Machine formats preserve API field values, including numeric timestamps.
See [reading command results](readable-output.md) for format and extraction details.

The existing command routes remain available:

```sh
openai admin:organization:projects retrieve --project-id proj_example
openai admin organization projects retrieve --project-id proj_example
openai projects retrieve --project-id proj_example
```

## Recover when the mutation outcome is uncertain

A timeout, connection loss, cancellation, or output failure can occur after the API receives a mutation.
A missing receipt does not prove the mutation failed. Local cancellation does not undo an accepted change.
Malformed or unexpected output also leaves the outcome unconfirmed, even if the process exits successfully.
Check the returned state before repeating create, update, or archive.

For an existing project ID, read the project without changing it:

```sh
openai admin projects retrieve --project-id proj_example --format json
```

If create returned no usable ID, inspect project listings in the same organization:

```sh
openai admin projects list --include-archived=true --max-items -1 --format jsonl
```

Compare the name and creation time. Project names are not unique.
Missing or inaccessible results do not prove that the API rejected the mutation.
An error during pagination can leave a partial listing. Check the command's exit status.
Resolve uncertainty before creating another project or repeating the mutation.

For details about a failed read, select structured errors:

```sh
openai admin projects retrieve --project-id proj_example --format-error json
```

Do not repeat an uncertain mutation merely to obtain structured error details.
For authentication or permission failures, inspect `openai help setup admin` and the selected credential's access.
Preserve the original error details when escalating an unresolved failure.

## Manage project service tiers

Use an Admin key to inspect a project's default tier and enabled optional tiers.

```sh
openai admin projects service-tier-settings retrieve --project-id proj_example
```

The update command sends the change without prompting. Supply at least one setting. The API preserves omitted settings.
Choose `standard`, `fast`, or `scale` as the default for automatic requests.
To use Fast as the default, enable Fast in the same update or keep it enabled.

```sh
# Replace the optional tiers and set the default together.
openai admin projects service-tier-settings update --project-id proj_example --enabled-tiers '["flex","fast"]' --default fast

# Allow only Standard.
openai admin projects service-tier-settings update --project-id proj_example --enabled-tiers '[]' --default standard
```

`--enabled-tiers` replaces the entire optional tier list.
Use a JSON array, repeat the flag with individual names, or supply comma-separated names.
Valid names are `flex`, `fast`, and `ultrafast`. An empty string also clears the list.
The value `all` includes future optional tiers. Organization restrictions and project eligibility still apply.
The CLI checks that the response confirms each requested change. Tier order does not matter.
If an update stops or returns conflicting settings, retrieve the settings before deciding whether to retry.

If either command returns HTTP 404, check the project with the same Admin key, organization and API address.

```sh
openai admin projects retrieve --project-id proj_example
```

If the lookup succeeds, check whether that API supports project service tier settings.
Organization settings apply more broadly. Do not use them to retry a project update.

## Check whether project API keys must expire

Use an Admin API key with `api.management.read`. Replace `proj_example` with your project ID.

```sh
openai admin projects api-key-expiry-policy retrieve --project-id proj_example
```

In this example, the project has no saved limit. The organization still
requires keys to expire within 7 days.

```text
Key expiration: Required
Maximum interval: 7d (604800 seconds)
Source: organization
Saved project limit: None
```

The interval starts when you create a key or update its expiration. If both the
organization and project set limits, the shorter one applies. If the limits
match, the API reports `project` as the source.

For scripts, add `--format json` and read `effective_max_expiry_seconds`.
If it's null, expiration is optional. Otherwise, `value` gives the limit in
seconds and `source` is `organization` or `project`. The project's own
`max_expiry_seconds` can be null even when the organization sets a limit.

Run `openai admin api-key-expiry-policy retrieve` to check the organization limit
alone. Both commands are read-only. You cannot set a policy with a project update.
