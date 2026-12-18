# Cost reports

`openai costs report` totals organization costs by project or line item over a date range.
It reads the public Costs API with your existing Admin key configuration.
Set `OPENAI_ADMIN_KEY` through your normal secret manager or environment.
An explicit `--admin-api-key` overrides `OPENAI_ADMIN_KEY`.
An explicit `--header` Authorization value overrides both, including when its value is empty.
For authentication failures with that header, correct or remove the header override first.
Otherwise, check the explicit Admin key when present, or its environment setting.
For permission failures, check the Admin key's access to organization costs and the selected organization.
A project API key cannot replace an Admin key.

```sh
openai costs report --from 2026-10-01 --to 2026-10-08 --timezone UTC --group-by project
openai costs report --from 2026-10-01 --to 2026-10-08 --project-id proj_example
openai --format json costs report --from 2026-10-01 --to 2026-10-08
openai costs report --from 2026-10-01 --to 2026-10-08 --export csv > costs.csv
openai costs report --since 30d --group-by project
openai costs report --period last-month
openai costs report --since 30d --group-by line-item --export csv
```

Use one date selector per report. With `--from` and `--to`, supply an inclusive start and exclusive end in `YYYY-MM-DD`.
Alternatively, `--since 30d` selects the 30 complete days ending at today's UTC midnight.
`--period last-month` selects the previous UTC calendar month.
On March 15, 2024, it covers February 1 through February 29.
For all of October, use `--from 2026-10-01 --to 2026-11-01`.
The Costs API reports whole UTC days. UTC is the default.
A named timezone works only when both local midnights coincide with UTC midnights.
The CLI rejects a partial UTC day before sending a request.
Use a start date after the Unix epoch. The API rejects a start timestamp of zero.

The default grouping is `--group-by project`.
Use `--group-by line-item` to total costs by billing line item and currency.
Repeat `--project-id` to filter several exact project IDs.
These IDs are literal strings, not `@file` references.
The root `--project` still sets the request header; it does not filter report rows.

## Output

The terminal shows the first and last included days and a total for each currency.
It rounds USD to cents after adding exact amounts. A positive charge below one cent shows `<$0.01`.
Credits below one cent keep their exact amounts. Rounded rows may not add up to the displayed total.
If exact addition exceeds the precision limit, the report keeps the rows and marks the total unavailable.

Project tables request current names from the Projects API, including archived projects.
Duplicate names include the project ID. Missing names and incomplete or inconsistent project lists leave the original IDs.
The CLI stops before printing a report if it detects a credential in a group label or currency.
Redirected text, JSON and CSV keep IDs and exact amounts without a name lookup or total rows.
Long rows can wrap in narrow terminals.
Missing or null group values appear as `(unattributed)`.
An empty string appears as `(empty project ID)` or `(empty line item)`.
Empty reports say `No cost records.` They do not invent a currency or a zero total.

The default JSON report contains one document with these fields.

```json
{"from":"2026-10-01","to":"2026-10-08","timezone":"UTC","start_time":1790812800,"end_time":1791417600,"group_by":"project","rows":[{"project_id":"proj_example","currency":"usd","amount":"12.34"}]}
```

`rows` always contains an array, including `[]` for empty reports.
Line-item reports set `group_by` to `"line-item"`. Each row contains `line_item`, `currency`, and `amount`.
For example, `{"line_item":"Input tokens","currency":"usd","amount":"12.34"}`.
The selected group field is a string or `null`.
`amount` is an exact decimal string. It never passes through binary floating-point arithmetic.
Trailing decimal zeros are removed. JSON keeps the full precision.
Negative amounts remain negative.
Very large exponents use exact scientific notation, such as `1e1000000000`, without expanding their zeros.
Each group and currency pair has a separate row.
Currency identifiers retain the API's spelling; the command does not convert currencies.
Rows sort by the selected group and currency, with unattributed rows first.
New unrelated API fields do not change the report schema.
The generated `openai admin organization usage costs` command still exposes the original API response and filters.

CSV writes `project_id,currency,amount` or `line_item,currency,amount` to stdout.
Use `--export csv` without `--format`; global `--format csv` remains unsupported.
CSV quotes commas, quotes, and newlines.
Formula-sensitive text cells receive an apostrophe prefix, including formulas after leading whitespace.
Text containing tabs or line breaks also receives that prefix.
Direct terminal output escapes display controls in text cells.
Redirected CSV preserves those characters after formula protection.
Numeric amounts remain exact decimal text.
Spreadsheet applications can round imported numbers. Use an exact decimal parser when consuming amounts.
CSV writes an empty cell for both null and empty group values. JSON preserves the distinction.
Use JSON when exact textual identifiers must remain unchanged.

The report supports `--format auto`, `text`, and `json`.
It rejects `--transform`, `--raw-output`, and other output formats.
It ignores stdin. Dates and filters come only from flags.
Existing request headers, endpoint overrides, organization context, TLS, and Admin authentication remain available.

## Compare two periods

```sh
openai costs report --since 30d --compare previous --group-by line-item
openai costs report --from 2026-10-01 --to 2026-11-01 --compare 2026-09-01..2026-10-01 --format json
```

`previous` selects the preceding period with the same number of UTC days.
With `--period last-month`, that period can cross a month boundary.
Explicit comparison dates use the same timezone and exclusive end as the primary dates.
Both requests use the same project filters and grouping.
Each row includes the current amount, comparison amount, and change (current minus comparison).
A group present in only one period has zero cost in the other period.
The command never combines currencies.
JSON includes `comparison_period` and adds `comparison_amount` and `change` to each row.
CSV adds the same two columns. The single-period output keeps its existing fields.
Both periods must finish successfully before the command prints any rows.

## Completion and failures

The command requests up to 180 daily buckets per page and follows every continuation cursor.
It continues across empty pages when the API reports more pages.
Missing or repeated cursors fail instead of silently returning an incomplete total.
If a nonempty bucket with both timestamps repeats byte for byte, the CLI stops without reporting ambiguous totals.
Missing amounts, values, or currencies also fail instead of becoming zero.
Missing or unknown result types fail; unrelated new fields are ignored.
Repeated report fields fail, including repeated `data`, `amount`, or `value` keys.

Each project/currency total permits at most 1,048,576 extra digits beyond its longest original API coefficient.
The report tracks original coefficient lengths across every page.
Previously accumulated digits cannot enlarge this arithmetic budget.
The report checks the budget before allocating alignment digits.
Source coefficient lengths and API response sizes have no new limit.
Output switches to exact scientific notation when plain output would insert more than 1,048,576 zeros.
For example, `1e1000000000` remains compact, and two equal opposite amounts cancel exactly.
Adding `1` to that amount exceeds the report's arithmetic budget and fails without output.
The generated Costs command preserves raw API access for records that exceed this report-specific budget.
This limits each total's precision expansion. Overall memory still depends on response sizes and the number of distinct totals.

When this budget is exceeded, the error prints a runnable command to inspect raw Costs options.
It also prints the report's converted `--start-time` and `--end-time` values.
Use those dates with `--format raw` and the reported API grouping, `project_id` or `line_item`.
Reapply the same project filters and request settings, including the endpoint, organization, credentials, headers, and TLS options.
The error does not copy those settings into a command because they can contain secrets.
Each generated Costs request returns one page.
Pass its `next_page` value as `--page` while `has_more` is true.
Do not treat one raw page as a complete report.

The CLI requires HTTP 200 for every Costs API page before it prints a report.
An accepted or partial response cannot establish a complete total.
Failures during Costs API requests, parsing or pagination cause a nonzero exit without a partial total.
Ctrl+C cancels requests and aggregation, then exits with status 130.
Output failures also exit nonzero; a redirected file can contain incomplete output.
Shell redirection can create or truncate its destination before the command runs.

This feature reports money returned by the Costs API.
It does not report token usage, estimate prices, change billing, or reconcile invoices.
Other usage and billing workflows remain separate.
No live organization account was used for the synthetic client tests.

API contract: [Costs reference](https://developers.openai.com/api/reference/resources/admin/subresources/organization/subresources/usage/methods/costs).
