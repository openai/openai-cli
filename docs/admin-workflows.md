# Admin workflows

Run `openai admin --help` to browse organization commands. Use `openai help setup admin` for credential setup.
Use an organization Admin key with permission for the actions you select.

## Organization commands

These examples use a project named `production` and a group named `engineering`.
Start with [offline previews](admin-action-previews.md) for project creation, invitations, and group access.
Interactive text asks for confirmation. Pipes, CI, redirected output, and machine output can apply changes immediately.
Keep `--dry-run` on the three write commands while exploring.

```sh
openai admin org projects list
openai admin org projects create production --geography eu --dry-run
openai org members invite alice@example.com --project production --dry-run
openai org groups grant engineering --project production --role member --dry-run
openai org keys list --project production
openai org usage report --since 30d --group-by project
openai org costs report --since 30d --group-by project
openai org audit
```

`--geography eu` requests `EU_STORAGE_PROCESSING`. The API checks organization eligibility.
Confirm the returned project ID and residency with `openai admin projects retrieve --project-id PROJECT_ID`.
If creation loses its response, list projects before issuing another create command.
The access commands match project and group names exactly. Use an ID when multiple names match.
Values starting with `proj_` select projects by ID. If a project name starts with `proj_`, use its actual ID.
An invitation grants the organization reader role and the requested project role after acceptance.
The grant command verifies the requested project role. The `member` and `owner` shortcuts select predefined project roles.
A leaf command's `--project` selects the target. A global `--project` before `org` sets the request header.
The audit reports enabled project keys whose owners lost access. It reports incomplete checks separately.

## Platform tasks and CLI coverage

| Platform task | CLI entry point | What you can verify |
| --- | --- | --- |
| List projects | `openai admin projects list` | Projects visible to this Admin key. |
| Create a project with residency | `openai projects setup` | The created project ID and the residency the API returns. Availability depends on the organization. |
| Invite a teammate | `openai projects setup --invite` | A project-scoped invitation. Acceptance requires the recipient. |
| Grant a group access | `openai projects setup --group-id` | The exact group and project role assignment. |
| Inspect project keys | `openai admin projects api-keys list` | Keys visible to the Admin API. Missing usage or owner metadata stays unknown. |
| Report usage | `openai admin usage report` | Activity measures by project or another supported grouping. |
| Report costs | `openai costs report` | Billed amounts by project or line item, with separate totals for each currency. |
| Audit organization keys | `openai admin audit` | Keys the API identifies as having inactive owners. The report identifies incomplete checks. |

An administrator cannot accept another person's invitation through these commands.
The audit cannot establish whether a key can perform a specific API operation.
The project key inventory excludes personal keys outside the project inventory.

## Find the right workflow

From a new terminal, run `openai` and choose `openai admin`.
The admin help links to local context, organization workflows, and project setup.
`openai auth status` shows the selected organization, project, and credential sources.
Use `openai profile --help` to save or switch defaults.

| Job | Terminal command | Public API or local operation | Result or limit |
| --- | --- | --- | --- |
| Select an organization or project | `openai profile set work --organization org_example --project proj_example` | Local profile registry | Create the profile first. Activate it with `openai profile activate work`. |
| Preview a project budget | `openai projects setup --name Reports --monthly-spend-limit-cents 500 --dry-run` | Local preview. Applying uses the Projects and project spend-limit endpoints. | The preview shows the monthly limit in USD cents. |
| Explain a user's access | `openai org access explain --project Reports --user-id user_example` | `GET /v1/organization/users/{user}/roles` and `GET /v1/projects/{project}/users/{user}/roles` | Reports role permissions and assignment sources. An unreadable scope makes the result partial. |
| Explain a group's access | `openai org access explain --project Reports --group-id group_example` | `GET /v1/organization/groups/{group}/roles` and `GET /v1/projects/{project}/groups/{group}/roles` | Reports organization and project roles separately. |
| Preview stale project keys | `openai org keys cleanup --project-id proj_example --unused-before 2026-01-01 --format json` | `GET /v1/organization/projects/{project}/api_keys` | Missing last-use data stays unknown. Applying requires one key ID and confirmation. |
| Preview stale organization Admin keys | `openai admin admin-api-keys cleanup --organization org_example --unused-before 2026-01-01 --format json` | `GET /v1/organization/admin_api_keys` | Applying requires the same organization, one key ID, a fresh last-use check, and confirmation. |
| Check project health | `openai org audit --project-id proj_example --health --format json` | Project key, user, group, service-account, and spend-alert reads | Reports visible assignments, project spend alerts, and checks the API could not complete. |
| Compare spending | `openai org costs report --since 30d --compare previous --group-by line-item` | Two time windows from `GET /v1/organization/costs` | Reports exact totals and changes for each line item and currency. Use `--export csv` for spreadsheets. |

For local configuration and precedence, see [profiles](profiles.md) and [authentication status](auth-status.md).
For date windows, decimal precision, and exports, see [cost reports](cost-reports.md).
For stale-key criteria, cleanup confirmation, and audit coverage, see [organization audit](organization-audit.md).

## Bootstrap a project with limits and permissions

Preview a new project with a monthly hard limit of USD 5 and file search disabled.

```sh
openai org projects bootstrap --name Reports --monthly-spend-limit-cents 500 --disable-tool file_search --dry-run
```

Add `--rate-limit MODEL:max_requests_per_1_minute=25` to set a supported model's request limit.
Use `--model-permission-mode allow_list` and repeat `--model-id` to replace the full model list.
Tool switches change only the selected hosted tools.
Add `--group-id GROUP_ID --group-role-id ROLE_ID` to grant access after the settings pass verification.
The command reads each requested setting back from the API before granting access.

Remove `--dry-run` to review the confirmation in a terminal.
When resuming setup, replace `--name Reports` with `--project-id PROJECT_ID` from the receipt.
The CLI checks existing settings before applying missing changes. The receipt includes commands for independent verification.

## Set up a project

List projects before creating one. Use the returned project ID for later reads.

```sh
openai admin projects list
openai admin groups list
openai admin projects roles list --project-id proj_example
openai admin projects create --help
```

Preview a project with EU residency, one pending invitation, and one group assignment.
Replace the example email, group ID, and project role ID with values from your organization.
Available residency configurations depend on the organization.

```sh
openai projects setup --name Reports --residency EU_STORAGE_PROCESSING \
  --email teammate@example.com --invite --role member \
  --group-id group_example --group-role-id role_example --dry-run
```

Remove `--dry-run` to review the confirmation in a terminal. Add `--yes` for a deliberate scripted write.
An invitation grants access after the recipient accepts. Read back the project, group assignment, and accepted membership.

```sh
openai admin projects retrieve --project-id proj_example
openai admin projects groups list --project-id proj_example
openai admin projects users list --project-id proj_example
```

If setup reports a partial result, use its project ID with `--project-id` to resume.
If project creation loses its response, list projects and identify the intended project before retrying.
The [project lifecycle guide](project-lifecycle.md) covers rename and archive.

## Inspect keys and spending

Run `openai org keys rotation-plan --owner service-account` to preview a replacement without changing access.
See [key rotation](key-rotation.md) for private file delivery and verification steps.

```sh
openai admin projects api-keys list --project-id proj_example --owner-project-access any
openai admin admin-api-keys list
openai admin limits --help
```

Project keys and organization Admin keys have separate inventories. Missing last-use data means the last use is unknown.
Inspect the exact project and key ID before deleting a disposable key. See [spend thresholds](spend-thresholds.md) for limits and alerts.

## Report the last 30 complete UTC days

```sh
openai admin usage report --since 30d --group-by project
openai costs report --since 30d --group-by project
```

Use `--format json` for structured data or `--export csv` for a spreadsheet.
For a repeatable comparison, use the same explicit `--from` and exclusive `--to` dates for both reports.
Usage measures have different units. Costs default to project totals. Use `openai costs report --since 30d --group-by line-item` for billing line items.
See [usage reports](usage-reports.md) and [cost reports](cost-reports.md) for fields and supported groupings.

## Audit organization keys

```sh
openai admin audit --format json
```

The audit reads visible projects and checks for keys whose owners lost access. Inspect the unknown checks before interpreting an empty result.
Use `openai admin audit-logs list` for organization events. See [organization audit](organization-audit.md) for the scope and exit codes.
