# Admin usage reports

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
Duplicate names include IDs. Unavailable names or failed lookups leave the original IDs.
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
Use the generated activity commands under `openai admin usage` to inspect raw API records.
Use `openai costs report` for billed amounts.
