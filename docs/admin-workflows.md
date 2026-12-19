# Admin workflows

Run `openai admin --help` to browse organization commands. Use `openai help setup admin` for credential setup.
Supply an organization Admin key through `OPENAI_ADMIN_KEY`. A project API key cannot replace it.
Request read access for each inventory, role scope, or report you need.
Setup also needs permission to change resources and read them back.
Local previews do not verify permissions, IDs, or residency eligibility.

Check `openai --version` before choosing a preview.
On v1.63.1, use [project setup](#set-up-a-project) to preview invitations and group assignments.
Use [project bootstrap](#bootstrap-a-project-with-limits-and-permissions) to preview a monthly budget.

## Organization commands

These examples use a project named `production` and a group named `engineering`.
The three [offline previews](admin-action-previews.md) below require a build with direct `--dry-run` support.
CLI v1.63.1 rejects this flag on project creation, invitations, and group grants.
Do not remove it to work around that error. Use the setup preview above.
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
Group IDs include 32 hexadecimal digits and values starting with `group_`, `TenantGroup_`, `ttngrp_`, or `tenantgrp_`.
If a group name has one of these forms, use the group's actual ID.
An invitation grants the organization reader role and the requested project role after acceptance.
The grant command verifies the requested project role. The `member` and `owner` shortcuts select predefined project roles.
A leaf command's `--project` selects the target. A global `--project` before `org` sets the request header.
The audit reports project keys whose owners lack access. It reports incomplete checks separately.

## Platform tasks and CLI coverage

The [Admin command reference](admin-reference.md) maps Platform tasks to CLI commands, public endpoints, permissions, and limitations.

## Find the right workflow

Run `openai admin --help` to review available commands.
The admin help links to local context, organization workflows, and project setup.
`openai auth status` shows the selected organization, project, and credential sources.
Use `openai profile --help` to save or switch defaults.
Use `openai org --help` to browse common workflows.

Run `openai explore` to browse all commands without an API key.
Press **Tab** with an empty search to see [workflow previews](command-insertion.md#workflow-previews).
You can also search by task. The first two suggested commands preview changes without making API requests.

```sh
openai explore "create a production project"
openai explore "invite a teammate"
openai explore "how much did I spend last month?"
openai explore "which keys are unused?"
```

Use `openai org costs report --period last-month` for the previous UTC calendar month.
Use `openai org usage report --period last-month --group-by model` to see usage by model.
The terminal shows current project names when the Admin API key can list projects.
For exact IDs and values, use `--format json` or `--export csv`.
For `openai org audit --unused-before 2026-09-01`, replace the example date with your UTC cutoff.
The audit also checks project health. It reports unknown last use separately and never deletes keys.

| Job | Terminal command | Public API or local operation | Result or limit |
| --- | --- | --- | --- |
| Select an organization or project | `openai profile set work --organization org_example --project proj_example` | Local profile registry | Create the profile first. Activate it with `openai profile activate work`. |
| Preview a project budget | `openai projects setup --name Reports --monthly-spend-limit-cents 500 --dry-run` | Local preview. Applying uses the Projects and project spend-limit endpoints. | The preview shows the monthly limit in USD cents. |
| Explain a user's access | `openai org access explain --project Reports --user-id user_example` | `GET /v1/organization/users/{user}/roles` and `GET /v1/projects/{project}/users/{user}/roles` | Reports role permissions and assignment sources. An unreadable scope makes the result partial. |
| Explain a group's access | `openai org access explain --project Reports --group-id group_example` | `GET /v1/organization/groups/{group}/roles` and `GET /v1/projects/{project}/groups/{group}/roles` | Reports organization and project roles separately. |
| Preview stale project keys | `openai org keys cleanup --project-id proj_example --unused-before 2026-01-01 --format json` | `GET /v1/organization/projects/{project}/api_keys` | Missing last-use data stays unknown. Applying requires one key ID and confirmation. |
| Preview stale organization Admin keys | `openai admin admin-api-keys cleanup --organization org_example --unused-before 2026-01-01 --format json` | `GET /v1/organization/admin_api_keys` | Applying requires the same organization, one key ID, a fresh last-use check, and confirmation. |
| Check project health | `openai org audit --project-id proj_example --health --format json` | Project key, user, group, service-account, and spend-alert reads | Reports visible assignments, project spend alerts, and checks the API could not complete. |
| Check project resources | `openai org audit --project-id proj_example --empty-projects` | Project health checks, API keys, files and vector stores | Storage needs a separate project API key in `OPENAI_API_KEY`. Membership alone cannot establish resource presence. |
| Review project permissions | `openai org audit --project-id proj_example --review-permission api.organization.projects.api_keys.write` | Project health checks and role lists for visible users and groups | The CLI checks predefined and custom roles. Repeat the flag for each exact permission ID. |
| Compare spending | `openai org costs report --since 30d --compare previous --group-by line-item` | Two time windows from `GET /v1/organization/costs` | Reports exact totals and changes for each line item and currency. Use `--export csv` for spreadsheets. |

Access reports show role assignments. They cannot guarantee that a specific request will succeed.
On a partial result, keep the readable scope. Check permissions for the missing scope before repeating the read.
A project name also requires permission to list projects. Use the exact project ID when possible.

For local configuration and precedence, see [profiles](profiles.md) and [authentication status](auth-status.md).
For date windows, decimal precision, and exports, see [cost reports](cost-reports.md).
For stale-key criteria, cleanup confirmation, and audit coverage, see [organization audit](organization-audit.md).

## Bootstrap a project with limits and permissions

Preview a new project with a monthly hard limit of USD 5 and file search disabled.

```sh
openai org projects bootstrap --name Reports --monthly-spend-limit-cents 500 --disable-tool file_search --dry-run
```

Add `--rate-limit MODEL:max_requests_per_1_minute=25` to set a supported model's request limit.
Use `max_tokens_per_1_day` for ordinary daily tokens and `batch_1_day_max_input_tokens` for daily batch input tokens.
Setup requires an integer for each requested field in the model's rate-limit record. Zero counts as a value.
If the initial list omits a requested field or returns null, setup stops before changing rates or granting access.
Setup may already have created the project. Use its project ID to resume.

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
openai admin invites retrieve --invite-id invite_example
openai admin projects groups list --project-id proj_example
openai admin projects users list --project-id proj_example
```

Use the invitation ID from the receipt. A pending invitation does not establish membership.
To resume the example, replace `--name Reports --residency EU_STORAGE_PROCESSING` with `--project-id proj_example`.
Use the actual project ID from the receipt. Keep the email, invitation, and group options.
With an existing project, `--invite` checks for a pending invitation or membership.
Only add `--send-first-invite` if you confirmed that setup stopped before sending the first invitation.
If project creation loses its response, list projects and identify the intended project before retrying.
The [project lifecycle guide](project-lifecycle.md) covers rename and archive.
Use an [offline preview](admin-action-previews.md#archive-a-project-or-remove-a-member) before archiving a project or removing a member.

## Inspect keys and spending

For an organization Admin key, follow [Admin key rotation](key-rotation.md#admin-keys).
Check the old key ID and all services that use it before creating a replacement.
Verify each service with the replacement before revoking the old key.
After revocation, check the inventory again. Inventory alone cannot prove that access stopped.

Newer builds offer `openai org keys rotation-plan --owner service-account` for an offline checklist.
CLI v1.63.1 lacks that command and private file delivery for service account keys.

```sh
openai admin projects api-keys list --project-id proj_example --owner-project-access any
openai admin admin-api-keys list
openai admin limits --help
```

Project keys and organization Admin keys have separate inventories. Missing last-use data means the last use is unknown.
Inspect the exact project and key ID before deleting a disposable key. See [spend thresholds](spend-thresholds.md) for limits and alerts.

## Report the last 30 complete UTC days

Run `openai usage summary` for completion requests, token counts, and reported costs across all activity.
The [summary](usage-reports.md#review-usage-and-costs-together) filters both sources by the selected project.

Use the individual reports for a breakdown by project.

```sh
openai admin usage report --since 30d --group-by project
openai costs report --since 30d --group-by project
```

Use `--format json` for structured data or `--export csv` for a spreadsheet.
For a repeatable comparison, use the same explicit `--from` and exclusive `--to` dates for both reports.
Check the exit status before using a report.
Combined usage reports can exit successfully with unavailable activities. Check `partial` and each activity’s status in JSON.
If either cost period fails, correct the failed read before comparing totals.
Usage measures have different units. Costs default to project totals. Use `openai costs report --since 30d --group-by line-item` for billing line items.
See [usage reports](usage-reports.md) and [cost reports](cost-reports.md) for fields and supported groupings.

## Audit organization keys

```sh
openai admin audit --format json
```

The audit reads visible projects and checks for keys whose owners lost access. Inspect the unknown checks before interpreting an empty result.
Use `openai admin audit-logs list` for organization events. See [organization audit](organization-audit.md) for the scope and exit codes.

## Check audit log collection

An empty event list can mean that no events matched your filters or that the organization has collection turned off.
Check the current setting with an Admin API key that has `api.audit_logs.read`.

```sh
openai admin audit-logs status
openai admin audit-logs status --format json
```

The command reads `GET /v1/organization/audit_log_settings` without listing events or changing settings.
Both `enabled` and `disabled` are successful results. JSON includes the boolean `enabled`.
If access is denied or the setting is unavailable, the command exits with an error. Treat the state as unknown.
To verify the target separately, use `openai admin retrieve --transform id --raw-output` with a key that also has `organization.read`.

If the result is `disabled`, an organization owner can select **Enable audit logging** under
[Data retention](https://platform.openai.com/settings/organization/data-controls/data-retention) in the dashboard.
The Admin API and CLI have no enable action. Once enabled, disabling collection requires contacting OpenAI.
