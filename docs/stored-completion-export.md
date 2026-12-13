# Export stored Chat Completions

Use `chat completions export` to save every matching stored Chat Completion to a new JSONL file.
The [list API](https://developers.openai.com/api/reference/resources/chat/subresources/completions/methods/list) returns only completions that used `store=true`.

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

- `--model` and `--metadata` select records on the server. Omit both to export all available records.
- Supply one `--metadata` object with string values. An empty object or `null` applies no metadata filter.
- `--order` sets timestamp order. The default is `asc`. Use `desc` for newest first.
- `--after` starts after a completion ID in the selected order.
- `--limit` controls the API page size. The CLI follows all pages, even when one page fills the limit.

You can pipe a single JSON or YAML object with these query fields. Explicit flags take precedence.
Set the destination separately with `--output` or `-o`.
Export does not support full-text, date, or tool filters.
Concurrent changes to stored records can affect paginated results.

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

Export does not fetch input messages. Use the [messages API](https://developers.openai.com/api/reference/resources/chat/subresources/completions/subresources/messages/methods/list) separately for one stored completion.

```sh
openai chat completions messages list --completion-id chatcmpl_example --format jsonl --max-items -1
```
