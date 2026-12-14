# Export stored Chat Completions

Compare two CLI binaries against the same synthetic API on loopback.
Use Python 3, Bash, Menlo, and the [shared replay tools](../README.md).
Build each binary from its own revision. Supply the full commit IDs and an empty directory outside the checkout.

```sh
bash scripts/demos/stored-completion-export/record.sh \
  /path/to/before/openai /path/to/after/openai \
  BEFORE_COMMIT AFTER_COMMIT /path/outside/repository/stored-completions
```

The [recorder](record.sh) uses isolated Bash terminals and a fake API key.
The [fixture](server.py) checks the model, page size, and cursor for each request.
It returns two records on the first page and one on the second.

1. The first build redirects `list` to `completions.jsonl`. The shell counts the records with `wc -l`.
2. The second build runs `export`. The CLI reports the filename, count, and completion of all pages.
3. The same export runs again. The CLI exits with status 1 before making another request.

The recorder checks the JSONL bytes, the receipt, the retry error, and the absence of temporary files.
It keeps the casts, transcripts, requests, and checksums with the media.
Review `comparison.gif`, `before.png`, `after.png`, and `retry.png` for clipped text and missing characters.
Keep the recordings outside Git.

## Compare local filters

Use an earlier build with `export` and a build with local filters.
Pass `--filters` after a fresh output directory.

```sh
bash scripts/demos/stored-completion-export/record.sh \
  /path/to/before/openai /path/to/after/openai \
  BEFORE_COMMIT AFTER_COMMIT /path/outside/repository/filtered-completions --filters
```

Both builds export from the same two pages. The first saves three records to `all.jsonl`.
The second checks dates, tool calls and response text before reading input messages.
Only the third record needs input lookup. Its second message page contains the search term.
The final command uses `--no-tool-calls` to save the other two records without reading input messages.
The recorder verifies all eight requests and compares all three files with the original records.
Review `comparison.gif`, `before.png`, `after.png` and `without.png`.
