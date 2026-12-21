# Upload, inspect, and download files

Use a project with access to Batch input downloads.
For restricted keys, check both the API key and your project role.
Uploads require Files Write. Listing, inspecting, and downloading files require Files Read.
Batch Read includes Files Read. Batch Write includes Files Read and Files Write.
Run the commands in the same project from an empty working directory in Bash or Zsh.
See [Files permissions](https://developers.openai.com/api/docs/guides/rbac).

Save this line as `sample file.jsonl`.

```jsonl
{"custom_id":"example-1","method":"POST","url":"/v1/responses","body":{"model":"gpt-6-luna","input":"Return the word blue."}}
```

Upload the Batch input file, inspect its metadata, and download the same file two ways.
These commands use only the Files API.
The `cmp` commands check that both downloads match the original bytes.

```sh
file_id=$(openai files upload "sample file.jsonl" --purpose batch --transform id --raw-output) &&
  if [[ "$file_id" == file-?* && "$file_id" != *[^a-zA-Z0-9_-]* ]]; then
    openai files get "$file_id" &&
      openai files download "$file_id" --output "downloaded copy.jsonl" &&
      openai files download "$file_id" > "redirected copy.jsonl" &&
      cmp "sample file.jsonl" "downloaded copy.jsonl" &&
      cmp "sample file.jsonl" "redirected copy.jsonl"
  else
    printf '%s\n' 'Upload returned no usable file ID. Check recent files before retrying.' >&2
    false
  fi
```

The API rejects downloads of `user_data` files. Use a downloadable file ID for content requests.

## Browse files in the terminal

Run `openai files list` to see the first screen of files in your terminal.
A 40-line terminal can show 38 one-line file rows, a table heading, and the controls.
A complete list that fits returns to the shell. Longer lists show the visible range, such as `Files 1–38`.
The preview waits for input. Press Space to see the next screen of loaded files.
At the last loaded file, Space requests one API page if more files remain.
A short page waits for another key, even when more files would fit on screen.
Press the up or down arrow to scroll one row.
Press `b` to go back or `q` to quit. The table keeps its column headings in view as you scroll.

Run `openai files list --pager` to enter the full-screen viewer immediately.
Interactive browsing requests one screen of file rows, leaving room for the table heading and controls.
Resizing changes the next request. Wrapped records can span multiple lines, and the last page can be shorter.
A smaller remaining `--max-items` reduces the request size.
An explicit `--limit` sets the page size. Script and print-only output keep the API's default.
The footer shows the visible files, such as `1–25` and `26–50`.
Files supplies no collection total. After an uncapped list finishes, the footer can show `51–60/60`.
With `--after`, positions start at the first returned file and omit the collection total.
Press `i` to print the loaded files once in your terminal history.
Space continues the same list inline. Compatible pages share one table heading.

If the CLI reports a missing API key, run `openai help setup` for instructions.
Use `openai files list --browse=false` to print the table directly to the terminal.

Use `--limit` to set the number of files requested per API page.
Use `--max-items` to cap the total number of files listed across pages.
For scripts, `--format json` returns one array of those files and `--format jsonl` prints one file per line.
An empty list produces `[]` in JSON and no lines in JSONL.

A page can return no files and still report more results.
During automatic pagination, the CLI stops with an error when the API omits a required cursor.
Use `--format raw` to inspect a single API page, including `has_more`.
For a small result set, try a larger page and keep the total small with `--max-items`.

```sh
openai files list --limit 10 --max-items 25
openai files list --purpose batch --limit 30 --max-items 1 --format json
```

## Find commands and complete paths

Use `openai files --help` to see upload, get, and download in workflow order.
Each command's `--help` explains its inputs and shows an example.
Help also works after a path or file ID without sending an API request.

The existing Bash, Zsh, fish, and PowerShell completion adapters support the first upload path.
[Reload an already loaded completion adapter](shell-completion.md) after updating the CLI.
The adapter completes literal filenames, including a leading `@`.
In PowerShell, quote a leading `@` or use `./@name` to avoid shell splatting.

## Upload paths and purpose

Upload takes a plain local path. Quote paths that contain spaces or shell characters.
The existing `--file` flag remains available:

```sh
openai files upload --file "upload space.txt" --purpose user_data
openai files create --file "upload space.txt" --purpose user_data
```

Provide one positional path or `--file`, not both.
Upload does not add or remove a leading `@`.
The following command uploads a file whose actual name starts with `@`:

```sh
openai files upload "@upload space.txt" --purpose user_data
```

For `upload space.txt`, use `"upload space.txt"`, without an added `@`.
The binary upload path does not use the JSON input expansion syntax.

Prefix a path starting with `-` with `./`:

```sh
openai files upload "./-notes.txt" --purpose user_data
```

Alternatively, place options before `--`. The CLI treats the following path as literal input:

```sh
openai files upload --purpose user_data -- "-notes.txt"
```

Use `./-` for a file named `-`. The existing `--file -` sentinel requests stdin.
Explicit stdin selection uploads bytes without interpreting them as whole-request JSON/YAML:

```sh
cat upload.bin | openai files upload --file - --purpose user_data
```

Only one parameter can consume stdin. File paths avoid shell conversion of binary pipelines.
See [shell and file input](shell-file-input.md) for stdin metadata and Windows shell differences.

Provide an explicit purpose through `--purpose` or supported JSON/YAML input. The CLI does not select a purpose for you.
The upload examples in this section use `user_data`. Select the purpose required by your API workflow.
The API applies purpose, file type, and size requirements.
See the [Files upload reference](https://developers.openai.com/api/reference/resources/files/methods/create) for current requirements.

## Upload a file in parts

Use `uploads create` when you already have separate parts of one file.
Supply the final filename, MIME type, purpose, and total byte count.
Keep the upload ID and each part ID until you finish.
The [Uploads API](https://developers.openai.com/api/reference/resources/uploads/methods/create) gives you one hour to complete the upload.

This Bash or Zsh example uses two existing files, `first.jsonl` and `second.jsonl`.
Their concatenation must form a valid Batch input file.
End the first file with a newline. These commands do not start a Batch job.

```sh
bytes=$(wc -c < first.jsonl) &&
  more=$(wc -c < second.jsonl) &&
  upload=$(openai uploads create --filename requests.jsonl --purpose batch \
    --mime-type text/jsonl --bytes "$((bytes + more))" --transform id --raw-output) &&
  test -n "$upload" &&
  first=$(openai uploads parts create "$upload" --data first.jsonl --transform id --raw-output) &&
  test -n "$first" &&
  second=$(openai uploads parts create "$upload" --data - --transform id --raw-output < second.jsonl) &&
  test -n "$second" &&
  openai uploads complete "$upload" --part-id "$first" --part-id "$second" --format json
```

Each `--data` takes one path or `-` for stdin.
An empty path fails locally. A zero-byte file still supplies a file.
The order of the repeated `--part-id` flags determines the order of the bytes.
Use the returned `file.id` for `files get` and `files download`.

To verify the assembled Batch file, replace `file-example` with that ID.
Choose an unused output path. A successful `cmp` exits with status 0 and prints nothing.

```sh
openai files download file-example --output assembled.jsonl &&
  (set -o pipefail
   cat first.jsonl second.jsonl | cmp - assembled.jsonl)
```

The optional `--md5` flag sends a checksum to the API.
The CLI no longer retries `uploads complete` automatically. It preserves the first error, including any checksum failure.
If completion returns a server error, the upload may already be complete.
Check recent files in the same project for the expected filename and size before starting another upload.
A matching name and size alone cannot verify the contents. A server error does not establish a checksum mismatch.

If you stop between parts, keep the confirmed IDs and send only the remaining parts before expiration.
The CLI does not discover missing part IDs or automatically resume an interrupted transfer.
To discard a pending upload, run `openai uploads cancel "$upload"` with its ID.
See [part limits](https://developers.openai.com/api/reference/resources/uploads/subresources/parts/methods/create)
and [completion requirements](https://developers.openai.com/api/reference/resources/uploads/methods/complete).

## Upload receipt and metadata

An interactive upload shows a short receipt after the API accepts the upload:

```text
Uploaded upload space.txt (13 B)
ID: file-example
Purpose: user_data

Inspect it: openai files get file-example
```

The receipt uses the returned filename, size, ID, and purpose.
The CLI omits the size when the API does not supply it.
The CLI shows complete responses for unfamiliar fields, malformed timestamps, or malformed status details.
The next command inspects metadata without downloading contents or selecting a local destination.
It preserves the executable and selected project, organization, and safe base URL.
Keep the same environment when copying it.
The CLI omits the suggestion when credential, header, or private-path overrides cannot be reproduced safely.
URLs containing user information, queries, or fragments also suppress the suggestion.
Credentials never appear in the suggested command.
A successful upload does not mean that downstream processing has finished.
When the returned status is `error`, the suggested inspection requests JSON to retain complete processing details.
An upload can return success while its status reports a processing error.

`files get` shows metadata, including the full ID and timestamps in your local time zone.
The date format depends on your shell locale.
For example, this ISO-style timestamp shows `created_at: 1700000000` in Los Angeles.

```text
Created at: 2023-11-14T14:13:20-08:00
```

The displayed fields depend on the API response.
`files get` retrieves metadata. Use `files download` for files that the API allows you to download.

The receipt and readable timestamps appear with automatic or text output when stdout and stderr are terminals.
Pipes, redirected stderr, and the existing `create` and `retrieve` commands keep their existing output.

## Download destinations

`--output PATH` writes the exact downloaded bytes to that path.
Its parent directory must already exist. An existing destination file is overwritten.
The CLI stages the complete transfer before changing an existing ordinary file.
A failed network transfer leaves that file unchanged.
The final local copy preserves links and permissions, but local write failures can leave partial contents.
The `-o` alias remains available. Replace `file-download-id` with the full ID of a downloadable file.

```sh
openai files download file-download-id -o "downloaded copy.bin"
```

Redirected stdout receives the exact contents, including binary bytes.
Upload receipts and metadata do not appear in downloaded contents.

When stdout is a terminal and you omit `--output`, the CLI displays text safely.
It saves binary content in the current directory under a random name such as
`file-<random>.pdf`. The CLI ignores server-suggested names and uses `.bin` for
unrecognized content. Use `--output` to choose a specific path.
Use `--output -` to force contents to stdout.
Successful save receipts go to stderr. Quiet mode and structured error selection suppress these optional receipts.
A receipt-write failure returns a nonzero status while retaining the completed download.

## Scripts and existing commands

`create`, `retrieve`, and `content` keep their existing names and flags:

```sh
openai files create --file "upload space.txt" --purpose user_data
openai files retrieve --file-id file-example
openai files content --file-id file-download-id --output "downloaded copy.bin"
```

Choose JSON explicitly when a script parses metadata:

```sh
openai files get file-example --format json > metadata.json
openai files retrieve --file-id file-example --format json > metadata.json
```

JSON retains the original timestamp fields and other API data.
Extraction and raw string output remain available:

```sh
openai files upload "upload space.txt" --purpose user_data --transform id --raw-output
openai files get file-example --transform filename --raw-output
```

Interactive receipts do not appear in JSON, extraction, or piped upload output.
`--quiet` suppresses upload receipts and retains the selected metadata output.
Error-output options do not change a successful upload's receipt or response data.
Installed commands preserve the executable used for the upload.
Development hints use `go -C CHECKOUT run ./cmd/openai` to retain the source directory.
See [reading command results](readable-output.md) for output formats.

Inspect command help without making an API request:

```sh
openai files upload --help
openai files get --help
openai files download --help
```

## Recover from a failed command

A command can fail after the API receives an upload.
A missing receipt does not prove that the upload failed.
Do not repeat an upload only to obtain its receipt or more error details.
Malformed HTTP 200 metadata can currently return exit status zero.
Treat unexpected output as unconfirmed, even when the process succeeds.

| Failure | Next action |
| --- | --- |
| Missing path, extra paths, or a positional path combined with `--file` | Provide one quoted path. Use `openai files upload "upload space.txt" --purpose user_data`. |
| Missing `--purpose` | Supply the purpose required by your workflow. The CLI does not choose it. |
| Missing local file or a directory instead of a file | Check the path relative to your current directory. Pass a readable file. Preserve a real leading `@`. |
| Permission denied | Check access to the source file or destination directory. Choose a location you can access. |
| HTTP 400 with `Not allowed to download files of purpose: user_data` | Use `files get` for metadata. Use a downloadable file ID to retrieve contents. |
| HTTP 400 or 422 | Correct the rejected parameter, purpose, or file contents before another upload. Consult the Files upload requirements. |
| HTTP 401 or 403 | Use `openai help setup` for credential instructions. Check the selected project and its resource permissions. |
| HTTP 404 | Check the complete file ID and selected project. A deleted, expired, or inaccessible file might be unavailable. |
| HTTP 429 rate limit | Wait before another request. Billing or quota errors require correcting the stated limit. |
| HTTP 409, timeout, connection loss, or HTTP 5xx | Inspect the file before repeating an upload. The API might have received the request. |
| Processing status `error` | Inspect the metadata and status details. Correct the underlying input or workflow before another upload. |
| Missing destination directory | Create the parent directory or choose an existing directory. Then download to an unused filename. |
| Failed download transfer | An existing ordinary `--output` file stays unchanged. Redirected and automatic output can remain partial. |
| Disk full or failure during the final local copy | The destination can contain partial bytes. Correct the cause before downloading to an unused filename. |
| Missing or malformed upload result, cancellation, or receipt write failure | Check for an accepted upload before repeating it. An absent receipt is not an upload rollback. |

If you have the file ID, inspect it without uploading again:

```sh
openai files get file-example --format json
```

If you do not have the ID, inspect recent files in the same project:

```sh
openai files list --purpose user_data --order desc --limit 20 --max-items 20 --format json
```

Use the purpose from your original upload.
Compare the filename, byte count, and creation time.
Filenames are not unique. This short list cannot prove that no upload exists.
Continue through older files when necessary.

For API details from a read request, use:

```sh
openai files get file-example --format-error json
```

Do not repeat an uncertain upload just to add `--format-error json`.
An upload can succeed even when the terminal or pipe cannot display its result.
The CLI does not undo an accepted upload when output fails.

An explicit ordinary destination remains unchanged until the complete transfer reaches local staging.
Failures during the final local copy can still leave partial files.
Automatic destinations and special paths retain their existing streaming behavior.
Shell redirection can truncate its destination before the CLI starts, even when the API request fails.
Choose an unused destination when recovering:

```sh
openai files download file-download-id --output "downloaded retry.bin"
```

The parent directory must already exist.
Check the command's exit status before using the download.
If you have an expected byte count or checksum, compare it with the downloaded file.
The command does not resume a partial download.
See [binary output guarantees](shell-file-input.md#binary-output) for concurrency, interruption, and filesystem limits.

Read requests can retry transient failures. The CLI does not automatically replay streamed file uploads.
Cancellation stops local work; it does not prove that the API discarded the upload.
A valid File response confirms upload acceptance. Its processing status describes later processing.

Recovery for API errors follows the [official error guidance](https://developers.openai.com/api/docs/guides/error-codes).
