# Project inventory and redacted export

Before archiving a project, check how many files it holds and how many people belong to it.
Use `openai inventory` for counts and settings. Use `openai inventory export` for individual records as JSON or YAML.
Both commands only read data.

```sh
openai inventory --project-id proj_example --only files,vector-stores,users
openai inventory export --project-id proj_example --only vector-store-files
```

The first command counts files, vector stores and project members. Vector stores organize files for search.
The second command shows which file IDs belong to each store. A file can belong to multiple stores.

The terminal groups results under Storage, Access and Settings. It shows the project status when available.
It puts counts first and flags incomplete checks above the results.
Redirected text keeps the completion count, including any required vector store discovery.
A zero count means a complete read found no visible records.
An incomplete read shows `Unknown` or the number of records found so far.
The export example retains your resource selection. Reuse your connection and profile options when running it.
Use [project configuration](project-configuration.md) to manage resources from a separate source file.

The summary can reveal sensitive policy settings, including the monthly spend limit and its enforcement status.
JSON keeps the original amount in cents and includes detailed coverage.

Use an ordinary API key for files/vector stores and an Admin API key for management
families. Both can be configured through the existing credential environment
variables. The command selects them separately; an admin credential is never used
as the fallback credential for a data-plane read. Literal Authorization overrides
(including `OPENAI_CUSTOM_HEADERS`) are rejected because they bypass that separation.
Known method/route override headers are rejected before reads:
`X-HTTP-Method-Override`, `X-HTTP-Method`, `X-Method-Override`,
`X-Original-URL`, and `X-Rewrite-URL`, including underscore variants.
A final request guard repeats the check. This does not certify arbitrary
intermediary behavior or a custom endpoint.
The API controls visibility and permissions. An absent credential or denied family
is an incomplete read, never evidence that the project contains no resources.

For one project, `--project-id` is literal (no `@file` expansion). It supplies the
outgoing project header when no project is configured. Any nonempty effective
project from flags, environment, profiles, or literal headers must match it;
conflicts fail before collection. The report retains this project ID, but reports
only whether organization context is configured; it never dumps header values.
Connection, proxy, mTLS, and organization settings use existing CLI policy.
Redirects and SDK retries are disabled for these reads.

## Multiple projects

Select exactly one project scope. Clear any configured project before selecting multiple projects.
Use the same organization and credentials throughout the run.

```sh
openai inventory --projects proj_one,proj_two --only users,api-keys
openai inventory export --all-projects --only project,rate-limits --format yaml
```

`--projects` accepts distinct IDs in input order. You can repeat the flag.
`--all-projects` uses the Admin API key to list visible projects, including archived projects.
Discovery calls `GET /organization/projects` without a project header. It follows the validated ID cursor.
For `--all-projects`, the CLI uses each validated list record for the `project` check.
It counts one source page for that record. The discovery section counts the actual list pages.
Explicit project IDs still use individual project lookups.
Other checks send the project ID with each request. They can fail even when the organization lists the project.
A project-scoped API key can fail on other projects. Use management selectors for an admin-only report.

The text view compares project status and resource counts in one row per project.
Include `project` in `--only` to see status totals.
`Unknown` means the status or count was unavailable. `Partial` means the CLI retained some records before a read failed.
The CLI prints the reason and any retained count below the affected row.
Policy values, vector store file checks, incomplete discovery and wide tables use the grouped view.
One export command preserves the project and resource selections in either view.

Multi-project JSON and YAML wrap the individual reports in a `projects` array.
The wrapper contains `schema_version` 1, `discovery` and `complete`.
Discovery reports its mode, status, validated page count, project count and any HTTP failure status.
Explicit selection skips discovery and reports status `explicit`.
Each project gets separate page and item budgets. Discovery also has its own budget.
The CLI streams reports in order. Any failed discovery or selected read makes the command exit nonzero.
Check the exit status and final `complete` flag before accepting output. A broken pipe can truncate the document.

## Coverage and projection

Without `--only`, inventory checks the 16 default resources.
Use commas or repeat the flag. Both commands below select the same resources.

```sh
openai inventory --project-id proj_example --only files,vector-stores
openai inventory --project-id proj_example --only files --only vector-stores
```

Place `--only` after `export` for JSON exports. With shell completion enabled, press Tab after a comma for more names.
The CLI rejects empty and unknown names before sending requests. It checks each resource once in registry order.
CLI names use hyphens. JSON uses underscores, so `vector-stores` appears as `vector_stores` in the report.

List calls request up to 100 items per page.
Inventory reads up to 1,000 pages per resource and retains up to 100,000 records across the report.
If a limit prevents a read, inventory marks affected resources `limit_reached`, keeps validated pages and exits nonzero.
For a larger file list, `openai --format jsonl files list --max-items -1` streams the original file records.
These records can include filenames and other fields that inventory omits. Check the exit code before using a total.
The `model_permissions` singleton accepts at most 100,000 model IDs; an
over-limit policy is not retained.

To include vector-store file metadata, explicitly select `--only vector-store-files`.
This reads vector stores as a labeled dependency if not separately selected, then
reads files for each discovered store. It can make many requests: at most 1,000
child request attempts, including failures, in addition to parent discovery. The
shared record limit also applies. A report includes `parent_discovery`,
per-store `parents`, and `unattempted_parents`; incomplete discovery never makes
unknown stores empty. Failed, denied, timed-out or disappeared stores are incomplete;
earlier validated pages remain. IDs, usage and status may be sensitive. File contents,
attributes and errors are omitted. This is not a transactional snapshot.
A store ID of `.` or `..` is marked `invalid_page` without a child request;
other known stores can still be checked.
`unattempted_parents` counts discovered stores not represented in `parents`.
A rejected ID has a per-store result even when no child request was made.

For vector stores and their files, inventory reads `created_at` and `usage_bytes` as signed 64-bit integers.
The accepted range is `0` through `9223372036854775807`, inclusive.
Negative values, fractions and larger integers invalidate the page.
An explicit `null` invalidates the page. Inventory omits these fields if a parent store lacks them.
Store `expires_at` and `last_active_at` can be null.
Each vector-store file must include all six retained fields in the table below.
Its `vector_store_id` must match the requested store.

Example: `openai inventory export --project-id proj_example --only vector-store-files`

Inventory projects one list record at a time. It commits a page only after validating the complete response.
Each page request receives a 60-second context deadline, including its body.
A transport that does not honor cancellation can outlast it. A root-family
page timeout marks that family `timed_out`; a vector-store-file timeout marks
the affected store `timed_out` and leaves the child family incomplete.
Earlier validated pages remain; other families and known stores can continue.
This is not an overall runtime limit.

| `--only` value | Reviewed GET route | Retained fields |
| --- | --- | --- |
| `project` | `/organization/projects` for `--all-projects`, otherwise `/organization/projects/{project_id}` | ID, object, created/archived timestamps, status |
| `files` | `/files` with explicit project header | ID, object, created/expiry timestamps, bytes, purpose |
| `vector-stores` | `/vector_stores` with explicit project header | ID, object, created/expiry/last-active timestamps, usage bytes, status |
| `vector-store-files` (opt-in) | `/vector_stores/{vector_store_id}/files` with explicit project header | ID, object, parent store ID, usage bytes, created timestamp, status |
| `users` | `/organization/projects/{project_id}/users` | ID, object, added timestamp, role |
| `groups` | `/organization/projects/{project_id}/groups` | Group ID, object, created timestamp, group type; project identity checked |
| `service-accounts` | `/organization/projects/{project_id}/service_accounts` | ID, object, created timestamp, role |
| `certificates` | `/organization/projects/{project_id}/certificates` | ID, object, created timestamp, active |
| `api-keys` | `/organization/projects/{project_id}/api_keys` | ID, object, created/expiry/last-used timestamps, owner access state |
| `rate-limits` | `/organization/projects/{project_id}/rate_limits` | ID, object, model ID, six documented numeric rate limits |
| `roles` | `/projects/{project_id}/roles` | ID, object, predefined-role flag |
| `hosted-tools` | `/organization/projects/{project_id}/hosted_tool_permissions` | Five named tools' `enabled` booleans (singleton) |
| `model-permissions` | `/organization/projects/{project_id}/model_permissions` | object, mode, model IDs (singleton) |
| `data-retention` | `/organization/projects/{project_id}/data_retention` | object, retention type (singleton) |
| `health-alert-rules` | `/organization/projects/{project_id}/health/alert_rules` | ID, object, enabled, version, created/updated timestamps |
| `spend-limit` | `/organization/projects/{project_id}/spend_limit` | object, threshold amount in cents, currency, interval, enforcement status (singleton)
| `spend-alerts` | `/organization/projects/{project_id}/spend_alerts` | ID, object, threshold amount in cents, currency, interval |

Spend-alert output is sensitive financial policy metadata, not a complete alert configuration. Notification channels, recipients, and subject prefixes are omitted. A 404 is incomplete because it can mean that the project or cursor was not found. Unknown selected currency or interval values are rejected as incomplete rather than silently dropped.

The hard spend limit is financial policy data; treat this output as sensitive. A 404 is incomplete because it may mean the project or the setting was not found, not a zero limit. Unknown currency, interval or enforcement values are rejected as incomplete rather than silently dropped.

Health-alert output is metadata only: names, conditions, filters, and notifications are omitted, so it is not a full alert configuration. IDs and enabled state can disclose monitoring posture. Pagination follows `next` even after empty pages; cursors over 8,192 bytes are rejected.

Data retention reports only the returned policy type. A 404 is incomplete, not a default policy; the type itself can disclose sensitive configuration.


Certificate names and nested details are omitted. IDs and active flags can reveal security posture; this is not a certificate validation or expiration audit.

Hosted-tool settings include only `file_search`, `web_search`, `image_generation`,
`mcp`, and `code_interpreter`. Other tools and unknown fields are omitted; these
settings do not establish a user's effective access.


Model permissions retain only the policy object, mode, and model IDs. An ID
that fails the conservative token check makes the family incomplete; a 404
is not treated as an empty or default policy. This policy alone does not
establish effective access under organization restrictions.

The key list explicitly uses `owner_project_access=any`, which requests all enabled
project keys visible to the caller. Disabled/deleted keys are not covered.
Access assignment lists do not establish effective permissions, inherited access,
or role permissions. Rate limits are not usage, quota availability, or spend limits.

Omitted families are named in every report. They include batches (the checked-in
schema describes an organization listing whose project scope is not verified),
responses, conversations, chat completions, assistants/threads, evals, fine tuning,
uploads, webhooks, skills, audio, model lists, vector-store files unless selected, file contents,
role permissions/inherited access, other spend limits, other hosted tools,
organization resources, and other unlisted families.
This is a supported-family metadata inventory, not a backup or universal export.
It is not a transactional snapshot; resources can change while pages are read.

The projector never copies raw records or unknown fields. It omits names,
filenames, emails, content, metadata, arbitrary nested objects, owner details,
secrets, and **all key values, including `redacted_value`**. That field's name is
not a safety guarantee. Identifiers/model tokens use conservative character checks
and configured-credential/key-pattern rejection; enumerations and numeric fields
are type checked. A suspicious selected scalar invalidates the page rather than
being printed. This cannot prove arbitrary unknown credentials are absent from
otherwise valid identifiers: identifiers remain potentially sensitive metadata.
Nonempty custom header values from flags and `OPENAI_CUSTOM_HEADERS` also
participate in identifier and cursor substring checks, even if overridden.
The explicit `OpenAI-Project` context is excepted because the report retains
that project ID. A match may reject the target or make a page incomplete;
short values can cause false positives. This is not a general secret scanner.
Review exported identifiers before sharing the report.

To bound this work, inventory accepts at most 128 total literal `--header`
entries and nonblank `OPENAI_CUSTOM_HEADERS` lines, and at most 32 KiB of
combined raw bytes, including blank lines. Overridden and `OpenAI-Project`
entries count toward these limits. A limit failure occurs before any API request.

## Machine and script contract

`inventory export` defaults to JSON. `inventory --format json` emits the same
schema. Both commands support `--format yaml`. `inventory` defaults to a text summary. Other formats, transforms, raw
output, request files, stdin inputs, and debug capture are unsupported. No normal
list-command or generated output contract is changed.

Schema version 1 contains:

- `scope`: project ID, explicit project context, configured/implicit organization
  context, and caller-visibility/snapshot limitations.
- `families_requested`: canonical selected family names.
- `api_key_owner_project_access`: the explicit `any` key filter.
- `complete`: true only when all **selected** families completed.
- `families`: one entry per root family, with `name`, `selected`, `complete`,
  `status`, validated `pages`, projected `items`, and optional numeric `http_status`.
  Only explicit selection adds a `vector_store_files` entry.
  Selecting `vector_store_files` without `vector_stores` sets `selected` and `dependency` to true on `vector_stores`.
- `omitted_families` and `redaction`: explicit coverage and projection boundaries.

Completion covers the selected reads and list enumeration. Inventory checks only the fields it uses.
It omits missing optional fields without supplying zero values.

Root family statuses are `complete`, `not_selected`, `permission_denied` (401/403),
`request_failed`, `invalid_page`, `limit_reached`, `timed_out`, or `cancelled`. A complete empty list means no
records were visible through that operation. `not_selected` is not completion.

Inventory discards an entire invalid page and keeps earlier validated pages.
Invalid objects, malformed pagination, repeated records or cursors, and project mismatches stop the affected root family.
Other selected families can continue within the remaining budgets.

For `vector_store_files`, a failed or invalid page stops reads for that store.
Inventory continues with other known stores unless cancellation or a limit stops collection.
The family reports `parent_discovery_incomplete` when discovery failed, even if all known stores succeeded.
After complete discovery, a failed store makes the family `incomplete`.
Cancellation or a limit during file collection takes precedence. Check `parent_discovery` and `parents` for individual outcomes.

Groups and roles pass `next` as `after`. Health alert rules pass `next` as `page`.
These lists can continue after an empty page with `has_more: true` and a valid, unused `next`.
Their final page must have `next: null`.
The group request describes `after` as a group ID. The response schema specifies no cursor alphabet.
Inventory encodes each cursor as one query value on the original route.
Groups and roles accept opaque cursors up to 4,096 bytes, excluding controls and detected credentials.
Inventory rejects unpaired surrogate escapes in group cursors before requesting another page.
Valid surrogate pairs, literal backslashes and genuine U+FFFD characters retain their decoded values.
For compatibility, groups also accept longer ID-shaped cursors within the existing request limits.
These longer cursors can contain ASCII letters, digits, underscores, hyphens, periods, or colons.
Other lists use the final record ID and check a supplied `last_id` on continuing pages.
Inventory never follows a server continuation URL.

Exit status is zero only for a complete selected inventory successfully written.
Invalid configuration, any incomplete family, cancellation, and output failures
return nonzero. Failure diagnostics contain fixed guidance and numeric HTTP status,
never upstream messages, response bodies, or header dumps. Cancellation stops
new reads and attempts to emit a partial report if the output sink remains writable;
a closed pipe or forced process termination cannot guarantee a complete JSON document.
A short write is an output failure. Scripts must check both exit status and parsed
`complete`; do not treat a partial JSON report as a successful snapshot.

Shell redirection truncates its target before the command starts. To preserve an existing export, write to a private temporary file in the same directory and replace the target only after a successful exit. Remove the temporary file on failure.

```sh
(
  umask 077
  tmp=$(mktemp ./inventory.json.XXXXXX) || exit 1
  trap 'rm -f "$tmp"' EXIT
  if openai inventory export --project-id proj_example --only files > "$tmp" &&
     jq -e '.complete == true' "$tmp" > /dev/null; then
    mv -f "$tmp" inventory.json
  else
    printf '%s\n' 'Inventory incomplete; target unchanged.' >&2
    exit 1
  fi
)
```

## Ownership and validation

`internal/commands/inventory` is handwritten and owns the registry, strict
projection, collection state, and report command. This distinct responsibility
cannot use ordinary list transformers, which preserve raw/unknown fields in
machine output. `internal/app` only registers the feature and supplies request
policy. No generated files or ownership inventories are edited.

Synthetic tests cover every supported family's projection and pagination,
credential reflection, untrusted fields, malformed pages, later-page failures,
permissions, cancellation, mixed credential selection, wire scope, debug rejection,
and short writes. Tests use fake credentials and loopback fixtures only.
Required SDK CODEOWNER review applies to request/authentication and JSON parsing
changes; peer review does not replace it.
