# Interactive vector stores

Open the workspace in a terminal:

```sh
openai vector-stores manage
```

Press Ctrl+G to switch between compact and expanded views. Both views show shortcuts at the bottom.
Use `openai vector-stores manage --full-screen` to start expanded, even when your terminal handles Ctrl+G itself.

In VS Code on Linux, Ctrl+G can open the terminal's recent-directory picker. Press Esc to dismiss it.
To switch views with Ctrl+G, add `"-workbench.action.terminal.goToRecentDirectory"` to the
`terminal.integrated.commandsToSkipShell` array in your VS Code `settings.json`.
This also forwards Ctrl+G to other programs in the focused terminal.
[VS Code terminal keyboard shortcuts](https://code.visualstudio.com/docs/terminal/advanced#_keyboard-shortcuts-and-the-shell)

`openai vector-stores` displays the available commands and returns to the shell.
The workspace uses your current API key, project, organization, and endpoint settings.

1. Select a store, or choose **Create store**.
2. Choose **Upload file**.
3. Choose **Browse files** or enter a local path.
4. Select **Upload**.
5. Wait for **File indexed. Ready to search.** The workspace shows its status checks while you wait.
6. Enter a question in **Search your files**.
7. Use Up and Down to preview each matching passage.
8. Press Enter to read the full passage.

Use Up and Down to select stores and store actions. Enter activates the selected item.
Questions wrap as you type or paste. Enter submits the full question.
From the search field, Tab selects **Search**. Up and Down move through the actions.
Escape returns from a passage to the selected result.
Escape from the results returns to the search field with your question intact.
Shift+Tab reopens the last results without another request.
Other fields select their submission action before sending a request.
Escape returns to the previous screen or cancels local work.
Ctrl+C exits and restores the terminal.

### Find a store and copy its ID

Press `/` to filter the loaded stores by name or ID.
Highlight a store with the arrow keys.

- Press `c` to copy the full ID, even when the row clips it.
- Press `r` to rename the store. Renaming keeps the same ID.
- Press `d` to duplicate the store. The new store gets a new ID.

You cannot edit a store ID. You can also press `c` in **Manage store** or **Store details**.
On a local Mac, the workspace uses the system clipboard.
Other sessions request clipboard access through OSC 52. Your terminal can decline that request.

### Use a name in commands

```sh
openai vector-stores list --name headphones
openai vector-stores retrieve --name headphones --transform id -r
openai vector-stores manage --name headphones
openai vector-stores search --name headphones --query "returns"
openai vector-stores files list --name headphones
openai vector-stores update --store-name headphones --name audio
```

Use `retrieve --name headphones --transform id -r` to print just the ID of a unique match.
Use `list --store-name headphones` to see all matches. The list command also accepts `--name`.

A name lookup checks all store pages in the current project. It needs permission to list stores.
Names must match exactly, including case. The list command shows all matches, subject to your pagination options.
Use JSON instead of raw page output with the name filter.
Other commands stop if they find no match or more than one matching store.
Pass the ID directly to skip lookup, for example `openai vector-stores manage vs_123`.

Use `--store-name` to select the source for update and duplicate. Both commands reserve `--name` for the new name.
Other commands that take a store ID accept either `--store-name` or `--name`.
With a store name, pass a required file or batch ID explicitly using `--file-id` or `--batch-id`.

### Duplicate a store

1. Press `d` on the source store.
2. Enter a name for the new store.
3. Press Enter to review the source ID, file count, and storage notice.
4. Press `y` to confirm.

Press Esc to edit the name. Press Esc again to cancel.

The command requires explicit confirmation with `--yes`.

```sh
openai vector-stores duplicate --store-name headphones --name headphones-copy --yes
openai vector-stores files list --name headphones-copy
```

The new store reuses the same uploaded files and creates a separate index. Storage charges can apply.
It copies metadata, expiration settings, file attributes, static chunking settings, and the description when available.
The source must have finished indexing all files. Unsupported chunking settings stop duplication before creation.
Avoid changing the source during duplication. The API does not provide an atomic snapshot.

Indexing continues after submission. Structured output contains the creation response, which can show zero files.
Check **Files** or run `openai vector-stores files list` with the new ID to check progress.
If indexing submission fails, the new store can contain only some files.
Check the reported ID before retrying. If creation was uncertain, check `openai vector-stores list` first.

### Upload several local files

1. Choose **Upload file** in your store.
2. Choose **Browse files**.
3. Press Space on each file you want to include. Space also removes a selection.
4. Press Enter on a file to review all selected paths.
5. Press Enter again to upload the selection.
6. If you see **Indexing batches**, choose a batch.
7. Choose **Batch files** to check indexing progress for each file.

You can select files across folders. Press Esc on the review screen to change your selection before uploading.
The workspace uploads one file at a time. It automatically splits larger selections into batches of up to 2,000 files.
Press Esc from a batch to see the other batches from the same upload.
**Options** applies the same attributes and chunking settings to all selected files.

If the workspace offers **r resume**, press `r` to continue. It reuses the IDs of successful uploads.
If the API does not confirm a write, check project Files or the store before trying again.
Leaving a partial upload keeps saved files in project Files.

### Manage uploads and indexing

An attachment failure retains the uploaded file ID.
Retry checks the existing attachment before sending another attachment request.
If store creation loses its response, refresh the store list before retrying.
If an upload loses its response, check the project's source files before uploading again.
Stopping local work does not delete files or stop remote indexing.
Created stores have no expiry policy by default.

Choose **Manage store** for details, renaming, expiration, metadata, existing files, batches, and store deletion.
Press `/` in the store list to filter loaded stores by name or ID.
Enter applies the filter. Escape restores the previous selection. **Load more stores** fetches another page.
Store details include size, activity, expiration, file counts, and an estimate of this month's storage usage.
The estimate uses the current size across the active part of the current UTC month.
It does not calculate billing charges.

Select a file in **Files** or **Batch files** to open its actions.
You can inspect details, read indexed text, edit attributes, or remove the attachment.
If the API reports more indexed text, the workspace labels the displayed page as partial.
For a file still indexing, choose **Watch progress** to follow its status.
Esc stops watching and returns to the file actions. Indexing continues on the server.
Attachment removal preserves the source file.
Store deletion preserves source files too.
Removal, deletion, and batch cancellation require the exact resource ID plus explicit confirmation.
Expired stores allow inspection and store deletion. Other mutations remain blocked.

**Attach existing files** offers a paginated file selector.
Enter toggles each file. **Attach selected** creates one file batch.
Batch actions show status and file counts, list files, refresh progress, and request processing cancellation.
The latest batch ID is prefilled in **Open file batch**.
The API does not list prior batches; other batches require a known ID.
Completed files remain attached when processing is cancelled.

**Options** supports typed attributes and custom chunking before upload or existing-file attachment.
Use a JSON object. These settings apply to the next attachment:

```json
{"attributes":{"category":"notes","revision":7,"published":true},"chunking_strategy":{"type":"static","static":{"max_chunk_size_tokens":800,"chunk_overlap_tokens":200}}}
```

Empty options use automatic chunking.
Metadata accepts string values. File attributes also accept numbers and booleans.
The workspace retains configured attachment options when recovering an interrupted upload or switching stores.
No management mutation receives an automatic retry.

Search shows matching passages and relevance scores.
It does not generate an answer.
The workspace reports additional matches when the API indicates more results.
Refine the question to narrow those results.

Existing direct commands remain available.
The workspace requires terminal input and output.
