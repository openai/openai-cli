# Usage summary replay

The baseline runs the completion usage report and the costs report separately.
The candidate runs `openai usage summary --since 7d`.
Both scenes read seven complete UTC days from the same two synthetic projects.
Each API returns two pages. The recorder checks all eight requests and both transcripts.

The expected totals are 30 requests, 20,000 input tokens, 3,000 output tokens and USD 3.12.
Costs cover all activity. The replay uses isolated Bash terminals, a local HTTP server and synthetic credentials.

## Reproduce

Use Bash, Python 3, Menlo and the [shared replay tools](../README.md).
Build each CLI from its corresponding clean checkout with `go build -o /path/to/openai ./cmd/openai`.
Supply the full Git commit IDs for those builds and an empty output directory outside the repository.

```sh
bash scripts/demos/usage-summary/record.sh \
  /path/to/before/openai /path/to/after/openai \
  "$BEFORE_SHA" "$AFTER_SHA" /path/to/evidence/usage-summary
```

Inspect `comparison.gif`, `before.png` and `after.png`.
The recorder logs the binary hashes and the supplied commit IDs.
The dates follow the UTC clock. Restart in a fresh directory if the recording crosses midnight UTC.
