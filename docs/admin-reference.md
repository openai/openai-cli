# Admin command reference

Run `openai org --help` for common jobs. Run `openai admin --help` for individual API operations.
Append `--help` to any command below before supplying real IDs.

## Before you start

1. Run `openai auth status` to check the active profile and credential sources.
2. Check the organization with `openai profile get work` if you use the profile named `work`.
3. Supply an organization Admin key through your secret manager for API operations.
4. Use a read-only key for inventory and reports.

Offline previews and profile commands need no key. API calls require permission for each endpoint they use.
A project key cannot replace an Admin key. An organization can restrict features such as residency.

## Platform coverage

Each row identifies a primary operation. A workflow can also read names, follow pages, or verify results.
The CLI uses public API paths. Replace each placeholder with the corresponding resource ID.

| Platform task | CLI entry point | Public API | Behavior and limits |
| --- | --- | --- | --- |
| Select a default project | `openai profile set` | Local | Save the ID, then activate the profile. Profiles never store API keys. |
| Find projects | `openai admin org projects list` | `GET /v1/organization/projects` | Results depend on visibility and the archive filter. |
| Inspect a project | `openai admin projects retrieve` | `GET /v1/organization/projects/{project_id}` | Check the returned ID and residency. |
| Create a project | `openai admin org projects create` | `POST /v1/organization/projects` | `--geography eu` requests European storage and processing. The server checks eligibility. |
| Rename a project | `openai admin projects update` | `POST /v1/organization/projects/{project_id}` | Use the project ID and new name. |
| Archive a project | `openai admin projects archive` | `POST /v1/organization/projects/{project_id}/archive` | [Preview the ID](admin-action-previews.md#archive-a-project-or-remove-a-member) on supported versions. The API offers no unarchive operation. |
| Inspect organization members | `openai admin users list` | `GET /v1/organization/users` | Pending invitations appear separately. |
| Invite someone | `openai org members invite` | `POST /v1/organization/invites` | Only the recipient can accept. |
| Check invitations | `openai admin invites list` | `GET /v1/organization/invites` | A pending record cannot prove email delivery. |
| Inspect project members | `openai admin projects users list` | `GET /v1/organization/projects/{project_id}/users` | Check group assignments separately. |
| Remove a project member | `openai admin projects users delete` | `DELETE /v1/organization/projects/{project_id}/users/{user_id}` | [Preview both IDs](admin-action-previews.md#archive-a-project-or-remove-a-member) on supported versions. Group access can remain. |
| Grant group access | `openai org groups grant` | `POST /v1/organization/projects/{project_id}/groups` | Check the group, project, and role before applying. |
| Inspect group members | `openai admin groups users list` | `GET /v1/organization/groups/{group_id}/users` | Listing groups alone does not check membership. |
| Inspect project roles | `openai admin projects roles list` | `GET /v1/projects/{project_id}/roles` | Role definitions differ from assignments. |
| Explain a user's access | `openai org access explain` | `GET /v1/projects/{project_id}/users/{user_id}/roles` | Also reads organization roles. Use `--group-id` to explain group access. |
| Find service accounts | `openai admin projects service-accounts list` | `GET /v1/organization/projects/{project_id}/service_accounts` | Match the owner ID before rotating keys. |
| Check the organization key expiry limit | `openai admin api-key-expiry-policy retrieve` | `GET /v1/organization/api_key_expiry_policy` | Projects can set a shorter limit. |
| Check whether project keys must expire | `openai admin projects api-key-expiry-policy retrieve` | `GET /v1/organization/projects/{project_id}/api_key_expiry_policy` | Pass `--project-id` to see the [effective limit and its source](project-lifecycle.md#check-whether-project-api-keys-must-expire). |
| Review key owners | `openai org keys list` | `GET /v1/organization/projects/{project_id}/api_keys` | Only visible project keys appear. Missing usage data stays unknown. |
| Review stale keys | `openai org keys cleanup` | `DELETE /v1/organization/projects/{project_id}/api_keys/{api_key_id}` | The default preview only reads. Applying checks one exact ID again. |
| Replace a service account key | `openai admin projects service-accounts api-keys create` | `POST /v1/organization/projects/{project_id}/service_accounts/{service_account_id}/api_keys` | Protect the response. Test the replacement before retiring the old key. |
| Create an Admin key | `openai admin admin-api-keys create` | `POST /v1/organization/admin_api_keys` | Choose a private destination explicitly. |
| Audit owner access | `openai org audit` | `GET /v1/organization/projects/{project_id}/api_keys` | The inactive-owner filter depends on backend support. It cannot prove key validity. |
| Check project resources | `openai org audit` | `GET /v1/files` | [`--empty-projects`](organization-audit.md#find-projects-without-visible-resources) checks keys, files and vector stores independently of membership. Storage needs a separate project API key. |
| Review project permissions | `openai org audit` | `GET /v1/projects/{project_id}/users/{user_id}/roles` | Repeat [`--review-permission`](organization-audit.md#review-project-permissions) for each exact permission ID. The CLI checks user and group roles, including custom roles. |
| Check organization alerts | `openai org audit` | `GET /v1/organization/spend_alerts` | Add `--organization-alerts`. Project alerts use a separate endpoint. |
| Review audit events | `openai admin audit-logs list` | `GET /v1/organization/audit_logs` | Organization event history differs from a configuration audit. |
| Compare costs | `openai org costs report` | `GET /v1/organization/costs` | Group by project or line item. Keep currencies separate. |
| Summarize activity | `openai usage summary` | `GET /v1/organization/usage/completions` | Also reads `GET /v1/organization/costs` for [all activity in the same scope](usage-reports.md#review-usage-and-costs-together). |
| Review usage | `openai org usage report` | `GET /v1/organization/usage/completions` | Each [activity](usage-reports.md) has a separate endpoint and supported groupings. |
| Check hard limits | `openai admin projects spend-limit retrieve` | `GET /v1/organization/projects/{project_id}/spend_limit` | [Limits](limits-workspace.md) explains gaps for soft budgets and tier changes. |
| Review model access | `openai admin projects model-permissions retrieve` | `GET /v1/organization/projects/{project_id}/model_permissions` | Allow and deny lists have different meanings. |
| Review hosted tools | `openai admin projects hosted-tool-permissions retrieve` | `GET /v1/organization/projects/{project_id}/hosted_tool_permissions` | Project settings apply across keys. |
| Review rate limits | `openai admin projects rate-limits list` | `GET /v1/organization/projects/{project_id}/rate_limits` | Project limits cannot describe all organization limits. |
| Check data retention | `openai admin projects data-retention retrieve` | `GET /v1/organization/projects/{project_id}/data_retention` | Check organization policy separately. |

To distinguish an empty event list from disabled collection, use [`openai admin audit-logs status`](admin-workflows.md#check-audit-log-collection).

Use [project service tier settings](project-lifecycle.md#manage-project-service-tiers) to inspect or change the default and enabled tiers.

## Output and failures

Use text for interactive reviews. Use `--format json` for scripts.
Usage and cost reports support `--export csv`. Use explicit dates for repeatable reports.

- Check the exit status before consuming output. The CLI writes diagnostics to stderr.
- An audit returns 0 with complete coverage, even with findings. Review `unknown` when it returns 1.
- Protect secret output. Check current state before retrying a failed write. The server can apply a change before losing its response.

See [admin workflows](admin-workflows.md) for runnable examples and [the configuration reference](cli-reference.md) for request settings.
