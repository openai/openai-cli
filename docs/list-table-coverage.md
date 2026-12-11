# CLI list table coverage

The CLI registers 46 of the 50 generated list operations. Aliases share the same operation.
The terminal tests also cover local lists, such as profiles and image history.

## Choosing a table

Interactive lists use a table when the primary ID and column headings fit.
Compact tables select stable columns. Additional scalar metadata stays available with `--format text`.
If the compact table would show only IDs, the CLI tries to show all scalar fields.
When those fields exceed the terminal width, the CLI reuses the compact table.
Each page can show additional fields again when they fit.
Lists without a compact layout show all scalar fields when they fit.
Disabled or banned organization users keep their account details in labeled output.
Use `--format json` for the original API data.

Project API key tables show the project, name, owner, masked key and full key ID.
The CLI adds `KEY STATUS` when the API supplies it. A dash means the record omitted the status.
Owner access and key status are independent. Inactive owner access, revocation times and configured spend limits need details.

Role tables show the name, full role ID, resource type, kind and permission count.
Assignment lists also show the number of inheritance sources.
A dash means the API omitted the source data. Zero means the API returned an empty array.

Models and webhook event types use dedicated viewers. Batch watch and other streams use their own output paths.

## When labeled details are useful

A single record can require details for the whole page.
Examples include diagnostics, ambiguous fields, unfamiliar nested data and IDs that cannot fit.
The schema tests cover these cases.

| API examples | What the CLI preserves |
| --- | --- |
| Batches with failures | Failed request counts and the error file ID. Successful batches use a table. |
| Audit logs | Event-specific actors, targets and changes. |
| External keys and external storage | Provider-specific settings. |
| ChatKit thread items, chat completions, chat messages, conversation items and response input items | Message content, tool calls and attachments. |

The configured tree excludes four generated fine-tuning operations.
These cover checkpoint permissions, jobs, job events and job checkpoints.

## Regression checks

`TestListSchemaExamples` reads the checked-in OpenAPI file and follows each response schema to its list items.
It checks required fields and uses fixtures when the API provides no populated example.
It adds scalar metadata to one row and checks the whole page.

Run the same test against a downloaded OpenAPI snapshot by setting `OPENAI_CLI_TEST_OPENAPI` to its absolute path.

```sh
go test ./cmd/openai -run '^TestListSchemaExamples$' -count=1
OPENAI_CLI_TEST_OPENAPI=/path/to/openapi.json go test ./cmd/openai -run '^TestListSchemaExamples$' -count=1
```

`TestMainListCommandsBrowseByDefault` and `TestMainListCommandsOpenPager` exercise the configured commands and aliases.
New API list endpoints need a schema case. The schema tests also check both dedicated viewers.
The tests check terminal headings and verify that the CLI waits for input before requesting another page.
