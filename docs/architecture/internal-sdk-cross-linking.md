# Internal Go SDK cross-linking

CLI checks use the released Go SDK pinned in `go.mod` by default. For a
same-repository pull request into `main` in `openai/openai-cli-internal`,
SDK maintainers can approve an export of a specific Go commit for that PR
and CLI head. Each new head needs its own approval. For development with
your own checkout, see [Linking a local Go SDK](../../CONTRIBUTING.md#linking-a-local-go-sdk).

The `Prepare Go SDK` workflow runs trusted tooling from `main`. With exports
disabled it produces a release manifest without requesting an SDK token.
When enabled, it uses a short-lived read-only App token to verify the SDK
approval and download the approved revision. It checks the archive digest
before staging source. Neither candidate executes in this job.

A separate preparation job checks out the CLI as data, downloads the verified
SDK artifact, and packages both for its workflow run. It executes only reviewed
workflow instructions and SDK download tooling from `main`, never a candidate
script or local action. Its repository token cannot read the Go repository.
Build, test, help, and CodeQL analysis jobs have `permissions: {}`: they restore
these fixed inputs through same-run artifact access, without a repository-read
token or App credential. Their job summaries show the selected Go commit or
the released dependency. Local module replacements are never committed.

Cross-linking applies to CI, help compatibility, and Go CodeQL analysis.
CodeQL analyzes candidate code without repository permissions and stages SARIF
without uploading it. A separate `workflow_run` job runs the publisher from
trusted `main`, verifies the source run, attempt, current PR merge commit or
branch, and fixed language categories, then uploads reports through GitHub's API.
It never checks out candidate code or executes artifact contents.

The required `CodeQL (actions)` and `CodeQL (go)` statuses belong to this trusted
publisher. They remain pending while analysis or publication is outstanding,
fail if analysis or report processing fails, and succeed only after both reports
have been processed. Analysis jobs have distinct `CodeQL analysis (...)` names. On a partial rerun,
the publisher verifies each language's latest executed job and uses the artifact
from that successful attempt; a missing report from a newer execution cannot be
replaced by an older report.
Stale results cannot complete a newer revision's statuses. The publisher becomes
active after it lands on `main`; internal required statuses remain pending until
that rollout completes.

Workflow definitions themselves remain trusted configuration subject to workflow
change approval. This isolation protects against executable CLI/SDK code; it does
not sandbox someone authorized to rewrite workflows and grant new permissions.
Candidate jobs can read their selected source snapshot and use the current run's
artifact service. The snapshot is deliberately shared with those builds; it is
not confidential from candidate code. They cannot use a repository-read token to
fetch other branches, history, or artifacts from other runs.

The publisher confines publication authority to the verified revision. It does
not attest that candidate-produced SARIF faithfully represents the analysis:
candidate builds can influence their own reports. Protecting report integrity
against malicious build code requires a separate analysis design.

If there is no approval for the current PR and head, checks use the released
dependency. Invalid approvals, authentication failures and checksum mismatches
fail preparation. If checks time out waiting for source, inspect
`Prepare Go SDK` first. Public and fork PRs, main pushes, merge queues and
releases keep their existing dependency behavior.

Reruns reuse the successful snapshot for the same event for up to seven days.
A later failed attempt does not invalidate an earlier successful one. Reopen
the PR to pick up a new approval or recover from an expired snapshot.
