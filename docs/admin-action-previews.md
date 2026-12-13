# Preview an organization change

Check each command’s `--help` for `--dry-run` first.
CLI v1.63.1 lacks direct previews for project creation, invitations, and group grants.
Use the [project setup preview](admin-workflows.md#set-up-a-project) for these changes on v1.63.1.
If the CLI rejects `--dry-run`, stop. Removing it can apply the change.

Use `--dry-run` to inspect a change without an Admin API key or any Admin API requests.
For destructive changes, see [archive a project or remove a member](#archive-a-project-or-remove-a-member).

```sh
openai admin org projects create production --geography eu --dry-run
openai org members invite alice@example.com --project production --dry-run
openai org groups grant engineering --project production --role member --dry-run
```

## Check the target

The preview shows the selected organization when the CLI knows its ID.
Otherwise, the Admin credential determines the organization.
Use `--organization` before the command to select an organization explicitly.

```sh
openai --organization org_example --format json org members invite alice@example.com --project production --dry-run
```

```json
{
  "dry_run": true,
  "action": "invite",
  "organization_id": "org_example",
  "project": "production",
  "email": "alice@example.com",
  "organization_role": "reader",
  "role": "member"
}
```

The preview checks local inputs. Only the API can validate residency values, permissions, EU eligibility, existing access, or name matches.
The CLI resolves names when you apply the change. Use an exact project ID for scripts.
The CLI treats a project selector starting with `proj_` as an ID.
Group IDs include 32 hexadecimal digits and values starting with `group_`, `TenantGroup_`, `ttngrp_`, or `tenantgrp_`.
Role selectors starting with `role_` or `role-api-project-` also select by ID.
Use the actual ID when a display name follows these patterns.
A missing ID cannot select a different resource through its name.

Project creation accepts the same flags, files, and piped input during preview and application.
The preview counts additional request fields without displaying their contents.
Review those fields in the original input before applying.

## Apply a change

1. Check the organization and project in the preview.
2. Remove `--dry-run` from the command.
3. Run the command in a text terminal.
4. Enter `y` to continue or press Return to cancel.

Invitations and grants use read-only requests to resolve names before confirmation.
The prompt shows the selected project ID. Grants also show the group ID and role ID.
Canceling sends no writes. Project creation requires no lookup before confirmation.

**Pipes, redirected streams, CI, transforms, and machine output apply changes without prompting.**
These modes preserve existing scripts. Keep `--dry-run` when inspecting their output.
The CLI prompts only when all three streams use terminals and both success and error output use text.

Use `--yes` for explicit approval. Combining `--yes` and `--dry-run` fails before any Admin API requests.

```sh
openai org groups grant engineering --project proj_example --role member --yes --format json
```

These rules cover the three commands above.
The combined `openai org projects bootstrap` workflow still requires `--yes` for unattended changes.
For a custom project role, supply the matching `--project-id` when resuming setup or bootstrap.
A new project cannot inherit a role ID scoped to another project.

```sh
openai org projects bootstrap --project-id proj_example --group-id group_example --group-role-id 'role_proj_example~0123456789abcdef0123456789abcdef' --dry-run
```

## Check the result

- Project creation returns the new project ID. Check its settings with `openai projects retrieve --project-id proj_example`.
- Invitations grant the organization reader role and the requested project role. A pending invitation still requires acceptance.
- Group grants verify the assigned project role. Existing matching access requires no additional grant.

These commands send at most one write per invocation.
If you lose the response, inspect the current state before running the command again.
A second invocation can create a second project.

```sh
openai admin org projects list
openai admin invites list
openai org access explain --project proj_example --group-id group_example
```

## Archive a project or remove a member

CLI v1.63.1 cannot preview either operation. Check the command's `--help` for `--dry-run` before continuing.
If the CLI rejects `--dry-run`, stop. Removing it can archive the project or remove the member.

Use exact IDs for these two operations. The CLI does not look up names or check current access during a preview.

```sh
openai admin projects archive --project-id proj_demo --dry-run
openai admin projects users delete --project-id proj_demo --user-id user_demo --dry-run
```

Archiving prevents further use and updates. The API has no unarchive operation.
Removing a member leaves their organization membership intact. Groups can still grant project access.

The preview accepts the same positional IDs, flags and piped JSON or YAML fields as the write.
For example, inspect a removal as JSON without sending a request.

```sh
echo '{"project_id":"proj_demo","user_id":"user_demo"}' | openai projects users delete --dry-run --format json
```

Check the organization and target IDs before removing `--dry-run`.
Both commands ask for confirmation in an interactive terminal outside CI.
Pipes, redirected streams and CI can apply the change immediately. Neither command takes `--yes`.
