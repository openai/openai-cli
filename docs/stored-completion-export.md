# Export stored Chat Completions

Use `chat completions export` to save every matching stored Chat Completion to a new JSONL file.
The [list API](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/list) returns completions stored with `store=true` or by default through your project's [API call logging setting](https://developers.openai.com/api/docs/guides/your-data#v1chatcompletions).
When creating a chat completion, pass `--store=false` to opt out for that request.

```sh
openai chat completions export --model model-demo --output ./completions.jsonl
```

Replace `model-demo` with the model ID from your stored Chat Completions.
Each line contains one complete API record, including returned choices, assistant messages, tool calls, usage, and metadata.
Treat this file as private. Assistant messages and tool arguments can contain sensitive data.

The CLI writes the receipt to stderr. For zero matches, it creates an empty file and reports the following result.

```text
Saved ./completions.jsonl
Stored completions: 0
All pages fetched.
```

## Select records

```sh
openai chat completions export --metadata '{"run":"demo"}' --order desc --limit 50 --output ./run.jsonl
openai chat completions export --after chatcmpl_example --output - --quiet
```

- `--model` and `--metadata` select records on the server. Omit both to scan all stored completions.
- Supply one `--metadata` object with string values. An empty object or `null` applies no metadata filter.
- `--order` sets timestamp order. The default is `asc`. Use `desc` for newest first.
- `--after` starts after a completion ID in the selected order.
- `--limit` controls the API page size. The CLI follows all pages, even when one page fills the limit.

Use `--request-file -` to read one JSON or YAML filter object from a pipeline.
The CLI waits for the producer to close the pipe, even after a complete object.
Without this option, automatic pipe detection can miss a delayed producer and export every record.
Use `--request-file filters.yaml` to read a file instead. These documents accept only
`model`, `metadata`, `after`, `limit` and `order`. Explicit flags take precedence.
Use `{"metadata":{"run":"demo"}}` to filter by run. The CLI rejects a string
in place of the object, including `{"metadata":"null"}`.
Set `OPENAI_UNTRUSTED_STDIN=true` for untrusted documents to keep `@` values literal.

```sh
printf '%s\n' '{"model":"model-demo"}' | openai chat completions export --request-file - -o -
```

Set the destination separately with `--output` or `-o`.
Concurrent changes to stored records can affect paginated results.

## Filter locally across pages

The CLI checks every page, even when the first page contains no matches.
Use local filters as command flags. The CLI keeps the search terms out of API requests.

```sh
# Find shipped orders in January, including January 31
openai chat completions export --from 2026-01-01 --to 2026-02-01 \
  --output-contains shipped -o orders.jsonl

# Search stored prompts for a tracking question
openai chat completions export --input-contains tracking -o -

# Find calls to lookup_order that mention a specific order
openai chat completions export --tool lookup_order --tool-call-contains A123 -o calls.jsonl

# Exclude responses that made a tool call
openai chat completions export --no-tool-calls -o replies.jsonl
```

- `--from` includes the start date. `--to` excludes the end date. Both use UTC and accept YYYY-MM-DD.
- `--input-contains` searches text in stored input messages.
- `--output-contains` searches response text, refusals and audio transcripts across all choices.
- `--tool` matches an exact, case-sensitive tool name in a returned call. Unused tool definitions are unavailable.
- `--tool-call-contains` searches the call ID, name, function arguments and custom input. Combine it with `--tool` to match the same call.
- `--has-tool-calls` requires at least one call. `--no-tool-calls` excludes completions with calls.
  Use one of these flags or omit both to include either type of completion.
  Scripts can also use `--has-tool-calls=false` for no calls or `--no-tool-calls=false` to require calls.

Text searches use case-insensitive literal substrings. Every supplied filter must match the completion.
The CLI saves the entire matching record and counts it once. It never adds input messages to JSONL.

Input search makes extra [message requests](https://developers.openai.com/api/reference/resources/chat/subresources/completions/subresources/messages/methods/list) for each completion that passes the other filters.
It stops at the first matching message or the last message page.
Large searches can take longer and count toward API rate limits. A failed lookup fails the export.
The CLI also stops when a filter needs a malformed field or a field with duplicate keys.

## Choose the destination

The CLI stages the export in the destination directory. It creates the requested file only after reading all pages.
It refuses existing files and symbolic links. It does not create missing directories.
On filesystems without hard links, the final copy can appear before the CLI finishes writing it.
Wait for a successful exit before reading the file.

Use `--output -` to stream JSONL to stdout. A later error can leave partial output.
A closed pipe fails the export. Check the export command's exit status.
Export accepts `--format auto` and `--format jsonl`. Both write complete JSONL records.
Use `--quiet` to suppress the receipt. Machine error formats also suppress receipts.

## Use list for other output

Use `list` for a record limit, field extraction, or a different format.
Both unlimited JSONL commands reject malformed pages and repeated pagination cursors.
The CLI preserves repeated records on a valid final page.

```sh
openai chat completions list --format jsonl --max-items -1
openai chat completions list --max-items 10 --format jsonl --transform id --raw-output
```

To read the input messages for one stored completion, list them separately.

```sh
openai chat completions messages list --completion-id chatcmpl_example --format jsonl --max-items -1
```
