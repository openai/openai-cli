# Flag value completion

Shell completion suggests known values without an API key or network connection.
Load the existing [completion script](shell-completion.md) for your shell.
Reload Bash and Zsh completion after upgrading to enable value suggestions.
Reload Zsh, Fish, or PowerShell completion to see descriptions of file purposes.
These shells keep descriptions separate from the value they insert. Bash lists the values by name.
Command descriptions identify operations that require an Admin API key on the standard API.
Older loaded Bash and Zsh scripts retain their previous value behavior.
Current scripts preserve literal colon arguments alongside static value suggestions.

Bash leaves closed empty quotes unchanged without suggestions.
Zsh also preserves empty quoted words and wholly quoted empty assignments, such as `'--format='`.
Type a value prefix inside the quotes before pressing Tab.
Zsh leaves completion unchanged after a quoted command alias. Leave command aliases unquoted in Zsh.
Bash also leaves input unchanged when a suggested insertion names a local directory.
Type the intended value explicitly in that case. File completion still includes directories.

## Admin commands and profiles

Type `openai org keys list --owner-project-access ` and press Tab to see the available filters.
Project setup suggests residency, tool names, roles, and model permission modes.
Cost comparisons suggest `previous`. The API checks whether the selected organization supports a region.

Use Tab after the global `--profile` flag or after `profile get`, `set`, `activate`, or `delete`.
The CLI reads saved names locally. It never sends a request or suggests profile values.
It omits names requiring shell quoting, detected credentials, and profiles with legacy endpoints.
Type the full name explicitly when you need one of these profiles.
The completion installer still treats its own `--profile` as a shell configuration path.

## Examples

Type a prefix, then press Tab.

```text
openai --format j<Tab>
json  jsonl

openai files upload sample.jsonl --purpose b<Tab>
batch

openai responses create --model gpt-6.2<Tab>
gpt-6.2-astra  gpt-6.2-sol
```

When the API schema declares a set of choices, the CLI can suggest them for that command.
For example, a CLI built with schema completion suggests `24h` after `openai batches create --completion-window 2`.
It suggests `flex` after `openai responses create --service-tier fl`.
Reload the completion script to use these suggestions. You can still enter a value manually.

The CLI also provides these command-specific suggestions:

- `--format` and `--format-error` suggest the CLI's supported output formats.
- Local Codex, tokenizer, image preview, and image preference commands suggest their supported `--format` values.
- `tokenizer count` and `tokenizer inspect` suggest the embedded encodings for `--encoding`.
- `@completion --profile` completes the path to a shell startup file. Quote `'@completion'` in PowerShell.
- `files upload --purpose` and `files create --purpose` suggest `assistants`, `batch`, `evals`, `user_data`, and `vision`.
- `uploads create --purpose` suggests `assistants`, `batch`, and `vision` for [multipart uploads](https://developers.openai.com/api/reference/resources/uploads/methods/create).
- `files list --purpose` also suggests known output purposes, such as `batch_output`.
- `files list --order` suggests `asc` and `desc` for creation time.
- `audio speech create` suggests audio formats for `--response-format` and `sse` or `audio` for `--stream-format`.
- `audio transcriptions create` and `audio translations create` suggest their respective `--response-format` values. Only transcription offers `diarized_json`.
  Individual models can support fewer formats.
- `embeddings create --encoding-format` suggests `float` and `base64`.
- `batches submit` completes one local JSONL path, either as its positional argument or after `--file`.
- `--model` suggests model IDs for Responses and Chat Completions creation,
  embeddings, moderation, image generation and editing, speech, and transcription.

The CLI excludes [retired fine-tuning purposes](fine-tuning.md) from upload and list suggestions.
The [Files list contract](https://developers.openai.com/api/reference/resources/files/methods/list) accepts a free-form purpose filter.
Suggestions do not restrict request values or choose a default purpose.

Both `--format json` and `--format=json` support completion. Model values also
support both forms. You can type any model ID your endpoint accepts.
Root flags also complete after nested commands, such as `openai responses create --format j`.
Colon arguments keep their boundaries, such as `openai responses create --input : --format j`.
Existing file completion, command aliases, and free-form flags keep their behavior.
No new command, flag, shell setup, or request validation is added.

Model suggestions are a short offline list from the public model catalog.
Use `openai models list` to check which model IDs your project can see.
Model visibility and endpoint compatibility are separate.

### Complete a file reference inside JSON

When a request flag expands nested file references, Tab completes the path in the current JSON string.
With `first.txt` and `second.txt` in the current directory, press Tab after `@sec` in this example.

```text
openai responses create --metadata '{"first":"@first.txt","second":"@sec
```

The shell completes `second.txt`. Finish the JSON and shell quoting before running the command.
You can use `@path`, `@file://path`, or `@data://path`. Earlier references keep their original spelling.
Keys, literal text, and strings inside explicit `-structured` input keep their normal meaning.
In Fish and Bash 3.2, complete the reference before closing its JSON string.
These shells leave an already closed argument intact when the cursor returns to the filename.
See [shell and file input](shell-file-input.md) for the request parsing rules.

### Try file-purpose descriptions

In Zsh, load the completion script for each binary you want to compare.
Type `openai files list --purpose`, add a space, then press Tab.
The menu shows which purposes identify inputs and which identify outputs.
