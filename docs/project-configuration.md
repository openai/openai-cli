# Manage project configuration

Use [inventory](resource-inventory.md) to inspect resources without changing them.
Use `openai admin config` to manage specific fields from local source files.
Inventory omits sensitive fields. You cannot apply an inventory report.

## Preview a change

Save this example as `organization.yaml`. Replace the example IDs with your configured organization and project.
Use a distinct workspace name for each configuration.

```yaml
version: 1
workspace: search-demo
organization: org_example
project: proj_example
resources:
  search:
    kind: vector-store
    ownership: create
    fields:
      name: Documentation
```

1. Check the file offline.

   ```sh
   openai admin config validate --file organization.yaml
   ```

2. Preview the changes with the matching profile or environment settings.

   ```sh
   openai admin config plan --file organization.yaml --out organization.plan.json
   ```

3. Review the source, target, actions, managed fields and any warnings.

4. Apply the plan only if you approve the changes. Replace `PLAN_SHA256` with the complete approval value.

   ```sh
   openai admin config apply --plan organization.plan.json --confirm PLAN_SHA256
   ```

5. Preview the same file again to check for unexpected changes.

   ```sh
   openai admin config plan --file organization.yaml --format json
   ```

Only `apply` changes OpenAI resources. Creating or keeping resources can incur charges.
The CLI uses your existing credentials. Keep secrets out of source files, metadata, archives and shell arguments.
Store plans, bundles and state privately. Plans include local paths, project IDs and fingerprints.
The CLI suppresses field values in previews except for access roles, identifiers and source references.
Inspect the source files before approving. The approval digest binds the reviewed inputs. It does not authenticate the author.

## Supported resources

The CLI restricts writes to these operations from the [API schema](../api_reference/openapi.transformed.yml).
Your account needs access to the corresponding service and operations.

| Kind | Managed fields | Lifecycle | Removal with `--prune` |
| --- | --- | --- | --- |
| `project` | `name` | Create within an organization or adopt the selected project by ID. Rename an active project. | Archive permanently with `--archive-projects`. This disables access. |
| `project-user` | `role` of `member` or `owner` | Add an existing user by `user_id` or adopt an existing membership. | Remove project access. |
| `vector-store` | `name` | Create or rename a vector store. | Delete the index and vector store. |
| `agent` | `model`, `name`, `instructions`, `metadata` | Create or update a reusable agent. | Delete the agent. |
| `skill` | Files in the skill directory or pinned bundle | Create a skill or publish an immutable version as the default. | Delete the skill and its versions. |
| `environment-template` | `name`, `skills` | Create or update a reusable environment template with pinned skill versions. | Delete the template. |
| `vault` | `name`, `metadata` | Create or update a vault. The CLI excludes credential values. | Delete the vault and its credentials permanently with `--allow-credential-loss`. |

Use an Admin API key for projects and memberships. Use an API key for the other resources.
The CLI uses the Agents beta API for agents, environment templates and vaults.
Service availability and permissions can vary. A successful preview cannot establish permission to create resources.

The CLI does not manage running environments, sessions, deployments, memory stores, vault credentials or key rotation.
The API schema lacks equivalent deployment and memory store operations.
Prewarmed environments lack a complete update and removal lifecycle.
An environment template describes future environments. A vector store provides indexed retrieval.

### Organization and access

Omit `project` only for organization-level project creation and related memberships.
Clear the configured project for this mode. Keep the matching organization configured.

```yaml
version: 1
workspace: product-access
organization: org_example
resources:
  product:
    kind: project
    ownership: create
    fields: {name: Product}
  analyst:
    kind: project-user
    ownership: create
    project_ref: product
    user_id: user_example
    fields: {role: member}
```

The CLI resolves `project_ref` after creating and verifying the project.
With a selected project, omit `project_ref`.
For existing memberships, set `ownership: adopt` and supply the same user ID in `id` and `user_id`.
The CLI checks the project and membership before adding a user.

## Sources, references and upgrades

You can write the manifest in YAML or JSON.
Each resource key establishes a persistent identity in the workspace.
Use `source` for one definition file. Use `include` to discover resource files or skill directories.
Each include uses the relative path as the resource key. A discovered skill directory requests creation.
Use `kind` beside `source` to specify an omitted kind. The CLI rejects conflicting kinds and nested sources.

```yaml
version: 1
workspace: helpers
organization: org_example
project: proj_example
include: ["agents/*.md"]
resources:
  search:
    kind: skill
    ownership: create
    directory: skills/search
    files: ["scripts/*.py"]
  runtime:
    kind: environment-template
    ownership: create
    fields:
      name: Search environment
      skills: [search]
  reports:
    kind: vector-store
    ownership: create
    depends_on: [agents/writer.md]
    fields: {name: Reports}
```

Save the following definition in `agents/writer.md`.
Replace the example model with one available to your project.
The Markdown body supplies `instructions`. The CLI rejects duplicate instructions in frontmatter.

```markdown
---
kind: agent
ownership: create
fields:
  name: Writer
  model: gpt-6.2-sol
---
Summarize the supplied report.
```

Provide `skills/search/SKILL.md` with YAML frontmatter containing a name and description.
The CLI includes this file automatically. List additional files explicitly.
A directory with no matching files for a declared glob fails validation.
Inspect all matched files before upload. The CLI never runs skill scripts.

The CLI resolves paths from the manifest directory. Wildcards apply only to the last path component.
Use portable relative paths with letters, numbers, underscores, periods and hyphens.
The CLI rejects hidden components, parent traversal, symlinks, special files and duplicate resources.
Use single documents without duplicate keys, aliases, anchors or explicit YAML tags.
The CLI rejects unsupported fields, reference cycles, missing references and unsupported kinds.
It processes dependencies first and sorts independent keys. An unresolved skill version blocks dependent writes.
The CLI accepts local files only. It does not expand `@file` or read configuration from stdin.

### Pin a GitHub skill

The separate `bundle` command reads GitHub at a full commit SHA.
Replace the repository, commit and path with the reviewed source.

```sh
openai admin config bundle --repo example/skills \
  --revision 0123456789012345678901234567890123456789 \
  --path skills/search --out search.bundle.json
```

For private repositories, add `--private` and configure a separate `GH_TOKEN` with read access.
The command rejects redirects, truncated trees, links and non-file entries within the skill.
It copies file bytes into a local bundle. It never extracts remote paths to disk.
A failed fetch produces no usable pin. Existing pinned files work offline during validation.

Replace `directory` and `files` with `bundle: search.bundle.json` and `sha256` containing the printed SHA-256.
Keep the digest as a string. Fetch each new revision to a new file.
Update both the file reference and digest. Preview the new origin with `plan --upgrade`.
The CLI rejects different bytes under the same GitHub commit and directory.

## Ownership, drift and recovery

- `ownership: create` records the ID after a verified creation. Keep this declaration on later runs.
- `ownership: adopt` requires an existing ID. Review adoption before allowing changes. The CLI never prunes adopted resources.
- A rename of a resource key requests a new identity. Removed keys default to `retain`.
- Use `--prune` to preview removals in reverse dependency order. The CLI blocks removals without verified ownership.
- Omitted unmanaged fields retain their remote values. The API supplies defaults for new resources.
- Removing a previously managed optional field clears it when the API supports clearing.
- Explicit null clears nullable fields. An empty instruction string remains a string. Empty skill lists remove template references.
- Metadata updates preserve keys outside this workspace's declared metadata. Empty maps release previously managed keys.
- Supply required fields on every run. The CLI rejects unsupported clears.
- `--force` allows a new preview after remote drift. It cannot override a target mismatch, missing resource or permission failure.
- `--format json` exposes operation status and reasons. A blocked plan exits nonzero and carries no approval value.
- `apply` verifies the plan, sources, current target and state. It checks the remote resource again before each write.
- Only one local process can hold the workspace lock. Other machines and API clients can still change resources.
- A concurrent change between verification and a write remains possible. The CLI provides no distributed lock or automatic rollback.

The CLI stores private state in `openai/config/WORKSPACE/state.json` under your user configuration directory.
State includes the API endpoint, organization, project, manifest path, resource IDs, origins, versions and fingerprints.
Keep the state file and the approved plan until recovery finishes.
The CLI records a pending operation before each write. It saves verified progress by atomic replacement.

If the CLI stops, inspect the last operation before resuming the **same plan**.

```sh
openai admin config apply --resume organization.plan.json --confirm PLAN_SHA256
```

Resume verifies completed resources and continues after known rejections.
The CLI never automatically repeats a write with an unknown outcome.
After independent verification, append one recovery option to the resume command.

| Verified outcome | Option |
| --- | --- |
| A resource exists with the reviewed fields | `--resolve RESOURCE_ID` |
| A skill upload succeeded | `--resolve SKILL_ID@VERSION`. The CLI checks the default version and archive contents. |
| A removal succeeded | `--resolve removed` |
| The service did not perform the write | `--resolve no-write`. This explicitly permits another attempt. |

The CLI protects uncertain creations from pruning. Do not guess an outcome or delete the state file.
For changes to approved inputs or completed resources, stop and investigate before proceeding.
