# Organization audit

Run `openai admin audit` to find project API keys whose owners lack project access.
Use an organization Admin API key with read access to the selected endpoints.
For setup instructions, run `openai help setup admin`.

```sh
openai admin audit
openai admin audit --format json
openai admin audit --project-id proj_example --format json
```

The audit reads every available page of non-archived projects.
With `--project-id`, the audit reads the selected project's API keys without listing organization projects.
For each visible project, it asks the API for enabled keys with inactive owners.
The audit requires the API to mark each finding's owner access as inactive.
The report includes expired keys if the API returns them.
Each finding shows the project ID and key ID.
Review the key and its owner before deciding whether to revoke it.
Inspect the project inventory with this command.

```sh
openai admin projects api-keys list --project-id proj_example --owner-project-access inactive
```

The Admin API controls visibility and classifies owner access.
The audit checks owner access as the API reports it. Key validity and last use remain unknown.
An audit with no findings means the API returned no matching keys in the pages read.

## Check coverage in scripts

`--format json` returns one object with `findings`, `unknown`, and project counts.
`project_list_checked` marks successful completion of project pagination.
`projects_visible` counts distinct project IDs accepted from the pages read.
Both fields apply to organization scans. A selected-project report uses `selected_project` for `scope` and gives the target `project_id`.
`projects_checked` counts projects whose key list completed.
`unknown` entries identify incomplete checks and include the HTTP status when available.
The audit preserves findings from successful pages when a later read fails.
Exit status 1 indicates incomplete coverage. Findings alone return status 0.
An authentication or request configuration error can occur before the report starts.
