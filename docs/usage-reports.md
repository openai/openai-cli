# Admin usage reports

## Review usage and costs together

Run `openai usage summary` with an organization Admin API key.
The default period covers the last 30 complete UTC days.

```sh
openai usage summary
openai usage summary --from 2026-10-01 --to 2026-10-08 --timezone UTC
openai usage summary --since 7d --project-id proj_example --format json
```

The summary counts requests, input tokens, and output tokens from the [Completions Usage API](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage/methods/completions/).
The [Costs API](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage/methods/costs/) supplies reported amounts for **all activity** in the same period and scope.
Each currency has a separate exact total. Both sources can lag behind activity.

The summary uses the organization and project from `openai auth status`.
It filters both API requests by the selected project, including when a saved profile selects that project.
Without a project, the summary covers the organization.
Use `--project-id` to filter by one exact ID. It must match any selected project.
Use the global `--project` flag to override a profile for one invocation.

Use `--since Nd` for complete UTC days or supply both dates.
The start date is inclusive. The end date is exclusive.
The default timezone is UTC. Both local midnights must coincide with UTC midnight.

### Interpret the summary

The CLI follows every page before printing totals. JSON uses decimal strings for exact counts and amounts.
The summary and individual reports require HTTP 200 for each data page.
HTTP 202 and 206 cannot establish complete totals, even when the response contains valid JSON.
Check `partial`, `completions.status`, and `costs.status` before using the results.

| Status | Meaning |
| --- | --- |
| `complete` | The API returned records and all required values. |
| `no_records` | The API returned no records. Completion counts show zero. Costs have no rows or implied currency. |
| `partial` | At least one completion record lacks a counter. That counter shows `unknown` in text and `null` in JSON. |
| `unavailable` | The API denied access or did not provide the endpoint. The summary omits totals for that source. |

A missing counter or unavailable source sets `partial` to `true`.
If both sources are unavailable, the CLI prints their statuses and exits with an error.
Authentication failures, invalid data, and stalled pagination stop the command without printing totals.
Use `--format text` or `--format json`. For CSV or breakdowns, use the individual reports below.

## Break down usage by activity

`openai admin usage report` reads the organization Usage API with an Admin API key.
Set `OPENAI_ADMIN_KEY` with your secret manager or environment.
`--admin-api-key` overrides this setting. An explicit Authorization header takes precedence.

```sh
openai admin usage report --since 30d --group-by project
openai admin usage report --from 2026-10-01 --to 2026-11-01 --format json
openai admin usage report --since 30d --activity embeddings --group-by model --export csv > usage.csv
```

The default report covers all usage activities for the last 30 complete UTC days, grouped by project.
Use `--period last-month` for the previous UTC calendar month.
For a rolling period, use a positive number of complete UTC days followed by `d`.
Use one date selector per report. Supply `--from` and `--to` together for explicit UTC dates.
The start date is inclusive. The end date is exclusive.

The Usage API reports different measures for each activity.
Use `--activity` to select one activity per report. The default is `all`.
For combined reports, the CLI reads the first supported activity on its own, then reads up to three activities at once.
It follows each activity’s pages in order and keeps the report in activity order.
With `--debug`, it reads one activity at a time to keep each request with its response.

| Activity | Measures | Groupings |
| --- | --- | --- |
| Completions and decisions | Input tokens, output tokens, model requests | project, user, api-key, model |
| Embeddings and moderations | Input tokens, model requests | project, user, api-key, model |
| Images | Images, model requests | project, user, api-key, model |
| Audio speeches | Characters, model requests | project, user, api-key, model |
| Audio transcriptions | Seconds, model requests | project, user, api-key, model |
| Code interpreter sessions | Sessions | project |
| File search calls | Calls | project, user, api-key |
| Web search calls | Calls, model requests | project, user, api-key, model |
| Vector stores | Maximum reported daily usage in bytes | project |

The report totals counters exactly. It takes the maximum of daily vector store observations.
Empty reports contain no rows. A null group ID identifies unattributed usage.
If any contributing record lacks a measure, the group reports that measure as unknown.
The Usage API can lag behind recent activity.

The terminal shows the first and last included days and separate activity tables.
It groups digits and totals additive counts across rows. A missing count keeps the corresponding total unknown.
A sum of project storage peaks would misrepresent daily usage. Vector store tables omit that total.
Project tables request current names from the Projects API, including archived projects.
Duplicate names include IDs. Missing names and incomplete or inconsistent project lists leave the original IDs.
The CLI stops before printing a report if it detects a credential in a group label.
Redirected text, JSON and CSV keep the original identifiers and counts without a lookup or total rows.

JSON includes the UTC period, grouping, and activities.
Each activity has a status and its own rows.
JSON encodes exact counts as decimal strings and missing measures as null.
A partial JSON report has `partial: true`.
CSV has one row per activity, group, and measure.
An empty value cell for a named measure means unknown.
Activities with unavailable data or no records have one status row.
CSV protects identifiers that spreadsheet programs may interpret as formulas.

Combined reports identify unsupported groupings and unavailable endpoints without reporting zero.
If no activity is available, the command writes the activity statuses and exits with an error.
The command reads every available page before writing output.
Request failures, invalid records, and a stalled cursor exit with an error.
If a nonempty bucket with both timestamps repeats byte for byte, the CLI stops without reporting ambiguous totals.
Use the generated activity commands under `openai admin usage` to inspect raw API records.
Use `openai costs report` for billed amounts.
