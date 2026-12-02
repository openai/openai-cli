# CLI list table coverage

SDK-1616 covers 53 generated list operations. The configured CLI exposes 49 of them through 125 command spellings. Aliases share their canonical operation.

The audit traces `list` and `list_*` operations to their response schemas in `api_reference/openapi.transformed.yml`. It also walks the configured command tree after aliases and handwritten actions are installed. The audit measures schema-based fixtures at 106 columns. Mock API checks exercise the new tables through the CLI in a terminal.

## Role lists and compact overviews

Role catalogs show the name, full role ID, resource type, kind, and permission count. Assignment lists also show the number of inheritance sources. A dash means the source data is unavailable. Zero means the API returned an empty source array.

Other compact overviews select stable fields from the declared API schema. They keep the primary ID complete. Use `--format text` for the role description, full permissions, and other labeled details. Use `--format json` for structured data.

Resource names below are canonical operation names. The method is `list` unless the table gives another method.

| Presentation | Generated operations |
| --- | --- |
| New role tables | `admin.organization.roles`, `admin.organization.groups.roles`, `admin.organization.users.roles`, `admin.organization.projects.roles`, `admin.organization.projects.groups.roles`, `admin.organization.projects.users.roles` |
| New compact resource overviews | `admin.organization.certificates`, `admin.organization.projects.certificates`, `admin.organization.invites`, `admin.organization.projects.groups`, `admin.organization.projects.rate_limits` (`list_rate_limits`), `admin.organization.projects.spend_alerts`, `admin.organization.spend_alerts`, `admin.organization.users`, `admin.organization.projects.users`, `beta.chatkit.threads`, `containers`, `containers.files`, `skills.versions`, `vector_stores.files`, `vector_stores.file_batches` (`list_files`), `videos` |
| Existing table | `admin.organization.admin_api_keys`, `admin.organization.groups`, `admin.organization.groups.users`, `admin.organization.projects`, `audio.voice_consents`, `batches`, `beta.assistants`, `files`, `models`, `skills`, `vector_stores`, `webhooks`, `webhooks.event_types` |

Models uses its existing catalog viewer. The Webhook Event Types action collects a single API response before rendering rows. Batch watch and other streaming actions use their own output paths.

## Labeled output

| Generated operations | Reason |
| --- | --- |
| `admin.organization.audit_logs` | Event-specific payloads carry actor, target, and change details. |
| `admin.organization.external_keys`, `admin.organization.external_storage` | Provider-specific configuration needs its labeled fields. |
| `admin.organization.projects.api_keys`, `admin.organization.projects.service_accounts` | The inventory renderer supplies project scope and masks secret fields. |
| `beta.chatkit.threads` (`list_items`), `beta.responses.input_items`, `beta.threads.messages`, `chat.completions`, `chat.completions.messages`, `conversations.items`, `responses.input_items` | Message content, tool calls, and attachments need room to display. |
| `beta.threads.runs`, `beta.threads.runs.steps` | Run actions, errors, usage, and step details need their labels. |

The renderer also uses labeled output when columns cannot fit. Unknown fields can use the full scalar table when they fit. Diagnostic records, such as failed videos and vector store files with errors, keep their details.

## Generated operations without a registered list command

The configured tree omits `fine_tuning.checkpoints.permissions`, `fine_tuning.jobs`, `fine_tuning.jobs` (`list_events`), and `fine_tuning.jobs.checkpoints`. Their generated declarations count toward the source inventory.

## Regression checks

- `TestMainListCommandsBrowseByDefault` and `TestMainListCommandsOpenPager` walk the configured tree and exercise aliases and list activation.
- `TestMainRoleListTable` and `TestMainRoleListTableDisplayModes` check real permission and assignment shapes, full IDs, narrow views, empty lists, and paging.
- `TestProjectListOverview` checks compact fields and the fallback for diagnostics and unfamiliar records.
