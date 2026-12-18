<div align="center">
  <h1>OpenAI CLI</h1>

  <p>The official command-line tool for the OpenAI REST API.</p>

  <p>
    <a href="#installation"><strong>Install</strong></a>
    ·
    <a href="#explore-commands">Explore commands</a>
    ·
    <a href="docs/cli-reference.md">CLI reference</a>
    ·
    <a href="#guides">Guides</a>
  </p>
</div>

<p align="center">
  <img src="./assets/openai-cli.png" alt="OpenAI CLI terminal showing commands for images, files, batches, and JSON output" width="80%">
</p>

> Looking for the coding agent? Use [Codex CLI](https://developers.openai.com/codex/cli).

## Installation

<a id="macos"></a>

### Installing with Homebrew

```sh
brew install openai/tools/openai
```

### Installing a prebuilt binary

<a id="linux"></a>
<a id="windows"></a>

Choose your system and processor under [release assets](https://github.com/openai/openai-cli/releases).
Before extracting or installing, [verify the filename and SHA-256](docs/installation.md#installing-a-prebuilt-binary) against the build attestation.

- **[Linux](docs/installation.md#linux)**. Use your distribution’s package or a verified tarball. On Alpine, prefer the tarball.
- **[Windows](docs/installation.md#windows)**. Choose **Extract All** for the ZIP. Run `.\openai.exe --version` in PowerShell from the extracted folder. Put `openai.exe` in `%LOCALAPPDATA%\Programs\OpenAI CLI`. Add that folder to your user `Path`. Reopen PowerShell.
- **[macOS](docs/installation.md#installing-a-prebuilt-binary)**. Choose the `arm64` ZIP for Apple silicon or `amd64` for Intel. Extract `openai` into `$HOME/.local/bin` on your `PATH`.

### Installing with Go

Use Go 1.26 or later. [Check your Go installation path](docs/installation.md#installing-with-go).

```sh
go install github.com/openai/openai-cli/cmd/openai@latest
```

### Checking and upgrading

If Bash or zsh cannot find the right `openai`, [check the selected executable](docs/installation.md#select-the-right-executable-in-bash-or-zsh).
Check your installation with `openai --version`. **Upgrades are manual by default.**
Run `brew upgrade --cask openai/tools/openai` for Homebrew. For other methods, repeat the [installation steps](docs/installation.md) with the new release.

On [supported private installations](docs/automatic-updates.md#supported-installations), use `openai updates enable` or `openai updates disable`.

## Quickstart

### Explore commands

Browse all commands alphabetically or type to search. Explore works offline without an API key.

```sh
openai explore
```

Use the arrow keys to highlight a command. Press **Enter** to see its help.
With [shell insertion](docs/command-insertion.md) enabled, **Enter** selects the command for editing.
Explore never runs the selected command.

With an empty search, press **Tab** to preview workflows such as **Invite a teammate**.
Press **Tab** again to return to all commands. Typing in either view searches the full catalog.
Try `count tokens offline`.

You can also search from a script.

```sh
openai explore "how much did I spend last month?"
openai explore "extract structured data"
```

See [workflow requirements](docs/command-insertion.md#workflow-previews) before running an example.

### Authentication

When you're ready to make an API request, run the setup guide for your shell.

```sh
openai help setup
```

For scripts, supply `OPENAI_API_KEY` through your environment or secret manager. [Create an API key](https://platform.openai.com/settings/organization/api-keys)

Run `openai auth status` to see credential sources and the selected organization and project.
Run [`openai doctor`](docs/doctor.md) offline to inspect overrides. Add `--online` to test model listing against a trusted endpoint. Add `--status` to read the public aggregate service summary without an API credential.
Use `openai profile --help` to save or switch organization and project IDs.
See [authentication status](docs/auth-status.md) and [local profiles](docs/profiles.md).

## Things to try

### Preview an admin workflow

```sh
openai org --help
openai org projects bootstrap --name Reports --monthly-spend-limit-cents 500 --dry-run
```

The preview works offline. It shows the project name and monthly limit before you create anything.
See [Admin workflows](docs/admin-workflows.md) for examples and [Admin command reference](docs/admin-reference.md) for API coverage.

### Send a request

```sh
openai responses create --input "Say this is a test"
```

New requests with input use `gpt-6.2-sol` on global, US, and EU OpenAI endpoints. Use `--model` to choose another model.

### Generate an image and save it locally

```sh
openai images generate --prompt "A tiny orange robot watering a houseplant"
```

Images are saved to `~/Downloads/gpt-images/`, and the command prints their paths.
Use `--output-dir` for an existing destination directory or `--name` for a filename.
Supported terminals can preview the result. See the [image guide](docs/image-generation-saving.md)
for editing, model selection, and preview settings.

### Upload a file and inspect its metadata

```sh
openai files upload report.txt --purpose user_data
openai files get file-example
```

Use your own local file and replace `file-example` with the ID returned by the upload.
Use the [Files guide](docs/files.md) to upload and download a Batch input file.

### Run requests in a batch

Submit a JSONL request file, then wait for the batch and download its results:

```sh
openai files upload requests.jsonl --purpose batch
openai batches create --input-file-id file-example --endpoint /v1/responses --completion-window 24h
openai batches wait batch_example --output-dir ./results
```

Replace the file and batch IDs with the returned IDs. The [batch guide](docs/batches.md)
includes a sample `requests.jsonl` and explains result files and failed requests.

### Export API data for a script

```sh
openai models list --format jsonl | jq '.id'
openai files list --format json > files.json
```

Choose `--format json` for a JSON document or `--format jsonl` for records.
The default output is readable text, **even in pipes**. The first example uses
[jq](https://jqlang.org/).

## Usage

Commands follow the API's resources:

```sh
openai <resource> [subresource...] <command> [flags...]
```

Browse commands and options with help. Help needs no API key or network connection.

```sh
openai --help
openai images generate --help
openai admin organization --help
```

`openai help COMMAND` and `openai COMMAND --help` show the same page.
Command groups list their available commands. Each action shows its usage, required inputs, and relevant flags.
When an action has an example, help shows it before the flag descriptions.
To read about one flag, append it after `-h`, as in `openai responses create -h --stream`.
For every flag's description, use `openai help --all responses create`.
Existing colon-separated commands, such as `openai admin:organization:usage completions`,
also work.

Scalar integer request flags use decimal even with leading zeros: for example,
`--max-output-tokens 0100` sends `100`. Explicit `0x`, `0o`, and `0b` prefixes
select hexadecimal, octal, and binary; use `0o100` to request octal `64`.
An optional sign and underscores between digits are supported.

### Admin requests

Admin endpoints use `OPENAI_ADMIN_KEY`, a separate
[admin API key](https://platform.openai.com/settings/organization/admin-keys).
For example, retrieve one day of organization usage:

```sh
openai admin organization usage completions --start-time 1735689600 --end-time 1735776000 --bucket-width 1d
```

### Output and errors

Successful JSON responses display readable text by default. Select a data format
explicitly when parsing results. Use `--transform` to extract fields with
[GJSON syntax](https://github.com/tidwall/gjson/blob/master/SYNTAX.md):

```sh
openai files get file-example --transform filename --raw-output
```

Errors go to stderr as readable summaries. Use `--format-error json` for API error
details, or `--transform-error` to extract error fields. Explicit `--format json`,
`jsonl`, `raw`, and `yaml` also apply to errors unless `--format-error` overrides
them; `--format-error text` restores summaries. API error details and `--debug`
logs can contain sensitive data: sanitize them before sharing.

`--debug` adds per-attempt HTTP timing. Add `--debug-body` for redacted JSON
previews or `--debug-sse --debug-event-timing` for bounded stream diagnostics.
See [HTTP debugging](docs/debugging.md) for capture limits and timing boundaries.

Check the command's exit status before using redirected results; a failed request
can leave an incomplete output file. See [reading command results](docs/readable-output.md)
for list formats, streaming, binary downloads, and error behavior.

### File input

Binary uploads take a plain path. JSON input flags can read a value from a local
file with `@path`:

```sh
openai files upload report.txt --purpose user_data
openai responses create --model gpt-6.2-sol --input @prompt.txt
```

For a complete request, `responses create`, `chat completions create`, `decisions create`, and
`responses input-tokens count` accept `--request-file request.json`.
Use `--request-file -` to wait for a pipeline, including delayed producers.
This also works with [`chat completions export` filters](docs/stored-completion-export.md).
Automatic pipe detection can miss delayed data and send a request without your settings or filters.
For [Decisions Playground exports](docs/decisions-playground.md), use `--image PATH` for each missing image.
For API token counting, use `openai responses input-tokens count --request-file request.json`;
the local `tokenize` command counts text without an API request.
Run `openai help piping` for tokenizer, upload, and script examples.

Use `OPENAI_UNTRUSTED_STDIN=1` when piping JSON or YAML from an untrusted source
so input cannot cause local file reads. In that mode, provide upload paths
explicitly as flags. To limit whole requests from stdin, set
`OPENAI_MAX_PIPED_INPUT_BYTES` to a positive byte count. Both modes default to no byte limit.
See [file arguments and encoding](docs/cli-reference.md#passing-files-as-arguments)
for escaping literal `@` values, JSON/YAML input, and text or base64 encoding.

### Shell shortcuts

Set up [shell completion](docs/shell-completion.md) to complete commands and file
paths. [Command insertion](docs/command-insertion.md) lets you search examples
with Ctrl+X, then Tab and insert them without running them.

The first eligible interactive run saves image-picker Tab shortcuts for future
Bash, zsh, and fish sessions. Open a new terminal to use them. See
[setup and removal](docs/image-picker-shell-setup.md) for requirements and opt-out.
In PowerShell, press Enter after `openai images generate` to open the picker.

## Guides

| Task | Guide |
| --- | --- |
| Set up project access, inspect keys, and report organization usage | [Admin workflows](docs/admin-workflows.md) |
| Inventory project resources and export redacted metadata | [Project inventory](docs/resource-inventory.md) |
| Validate, preview and apply managed resources | [Project configuration](docs/project-configuration.md) |
| Generate, edit, save, and preview images | [Images](docs/image-generation-saving.md) |
| Generate a JSON schema or check one offline | [Schema helper](docs/schema.md) |
| Upload and download files | [Files](docs/files.md) |
| Export stored Chat Completions to JSONL | [Stored Chat Completions](docs/stored-completion-export.md) |
| Submit batches and collect results | [Batches](docs/batches.md) |
| Create vector stores, upload files, and search | [Vector stores](docs/vector-store-workspace.md) |
| Replay a Decisions Playground request | [Decisions](docs/decisions-playground.md) |
| Generate speech and work with audio | [Audio](docs/audio-workbench.md) |
| Inspect and count tokens locally | [Tokenizer](docs/local-utilities.md) |
| Test webhook handling | [Webhooks](docs/webhook-testing.md) |
| Parse results in scripts | [Output formats](docs/readable-output.md) |
| Configure headers, mTLS, and file input | [CLI reference](docs/cli-reference.md) |

> [!TIP]
> **Managing OpenAI resources with Terraform?** Use the official
> [OpenAI Terraform provider](https://github.com/openai/terraform-provider-openai)
> to manage projects, service accounts, rate limits, and other supported resources
> as infrastructure as code.

## Use the CLI from a coding agent

The optional [OpenAI CLI skill](skills/openai-cli/SKILL.md) helps a shell agent choose API commands and interpret their output.
Install the CLI in the environment where the agent runs.

Try this first instruction in your coding agent.

> Run `openai doctor --format json`. Summarize any missing settings without showing credentials.
> Find the batch submission command with `openai explore "upload a file and run a batch"`.
> Show the command and its required inputs. Stop before uploading files or changing settings.

Both commands work offline. The [batch guide](docs/batches.md#prepare-and-submit) includes a sample input file.

From your project, use GitHub CLI to install the skill from a tagged release that includes it:

```sh
gh skill install openai/openai-cli openai-cli --agent codex --scope project
```

Choose your agent with `--agent`. Options include `claude-code`, `cursor`, `gemini-cli`, and `github-copilot`.
Run `gh skill install --help` for the full list. Use `--scope user` to share the skill across your projects.

For an unreleased checkout, use its local path instead:

```sh
gh skill install /path/to/openai-cli openai-cli --from-local --agent codex --scope project
```

For manual installation, copy the entire `skills/openai-cli` folder into the appropriate skills directory.

| Agent | Current project | All projects for this user |
| --- | --- | --- |
| Codex | `.agents/skills/` | `~/.agents/skills/` |
| Claude Code | `.claude/skills/` | `~/.claude/skills/` |

Start a new agent session in the target project. For example, ask “Upload requests.jsonl to OpenAI for a future batch.”

## Development

To install from source, follow the [Go installation instructions](docs/installation.md#installing-with-go).

`scripts/run` is a development helper for running the CLI from a cloned checkout:

```sh
./scripts/run --help
```

See the [development instructions](CONTRIBUTING.md#running-and-building-locally)
for its dependency, credential, path, and exit-status behavior.

To test against another OpenAI Go SDK version, use `./scripts/link`:

```sh
./scripts/link github.com/org/repo@version
./scripts/link ../path/to/openai-go
```

With no arguments, it uses `../openai-go`. See [CONTRIBUTING.md](CONTRIBUTING.md)
for setup, checks, and repository structure.

## Contributing

Please share bug reports and feature requests through [GitHub issues](https://github.com/openai/openai-cli/issues).
Pull requests are limited to repository collaborators; we do not accept pull requests from non-collaborators.
See [CONTRIBUTING.md](./CONTRIBUTING.md) for the contribution policy and development guide.
See the [security model](docs/architecture/security-model.md) for trust boundaries.
For security vulnerabilities, follow [SECURITY.md](SECURITY.md).

## License

Copyright 2026 OpenAI

This project is licensed under the [Apache License 2.0](LICENSE).
