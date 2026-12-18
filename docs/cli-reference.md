# CLI configuration and input reference

For installation and common tasks, see the [README](../README.md).
See the [Admin command reference](admin-reference.md) for permissions, previews, exit codes, and Platform coverage.
In an interactive zsh with command insertion enabled, type `openai` on a line by itself.
If the reference exceeds the terminal height, it opens at the top.
Scroll with the wheel, arrow keys, or Space. Press `q` to show the rest, or Escape to leave early.
Each line stays in your terminal history.

When the footer says `Start typing your next command`, type to continue at your zsh prompt.
Press Enter at that prompt to run the command. An initial `q`, `Q`, or Space keeps its pager action.
To enable command insertion for the current zsh session, run:

```zsh
source <(openai @completion zsh --suggestions --suggestions-only)
```

Command chains such as `openai; pwd` print help and continue immediately.
Explicit help, pipes, redirects, and shells without this integration also use ordinary output.

## Find a command offline

Use `openai auth status` to check the selected organization and project.
Use `openai explore "files permissions"` to find [Files access requirements](files.md).

Append `--help` to a partial command to see which required flags you still need.
For example, `openai batches download batch-example --help` shows `--output=PATH`.
Help checks the command line without reading request files or piped data. The API can require additional inputs.
Commands with custom input instructions keep them.

Inspect one flag with `openai responses create -h --model` or list every flag with `openai help --all responses create`.

## Environment variables

| Environment variable | Required | Default value |
| --- | --- | --- |
| `OPENAI_API_KEY` | no | `null` |
| `OPENAI_ADMIN_KEY` | no | `null` |
| `OPENAI_ORG_ID` | no | `null` |
| `OPENAI_PROJECT_ID` | no | `null` |
| `OPENAI_WEBHOOK_SECRET` | no | `null` |
| `OPENAI_BASE_URL` | no | `https://api.openai.com/v1` |
| `OPENAI_CLI_NO_UPDATE_CHECK` | no | unset |
| `OPENAI_CUSTOM_HEADERS` | no | `null` |
| `OPENAI_MTLS_CLIENT_CERT_FILE` | no | `null` |
| `OPENAI_MTLS_CLIENT_KEY_FILE` | no | `null` |
| `OPENAI_UNTRUSTED_STDIN` | no | `false` |
| `OPENAI_MAX_PIPED_INPUT_BYTES` | no | Unset. A positive byte count limits whole requests from stdin in either mode. |

## Global flags

- `--api-key` (can also be set with `OPENAI_API_KEY` env var)
- `--admin-api-key` (can also be set with `OPENAI_ADMIN_KEY` env var)
- `--organization` (can also be set with `OPENAI_ORG_ID` env var)
- `--project` (can also be set with `OPENAI_PROJECT_ID` env var)
- `--webhook-secret` (can also be set with `OPENAI_WEBHOOK_SECRET` env var)
- `--mtls-client-cert-file` (can also be set with `OPENAI_MTLS_CLIENT_CERT_FILE` env var)
- `--mtls-client-key-file` (can also be set with `OPENAI_MTLS_CLIENT_KEY_FILE` env var)
- `--help` - Show command line usage
- `--debug` - Log redacted HTTP headers and per-attempt timing to stderr. Bodies are omitted by default.
- `--debug-body` - Add bounded, redacted JSON request and response previews. Requires `--debug`.
- `--debug-sse`, `--debug-event-timing` - Add redacted SSE frame previews and observed data-frame timing. Requires `--debug`.
- `--debug-max-bytes`, `--debug-max-events` - Bound capture diagnostics without limiting API payloads. See [HTTP debugging](debugging.md).
- `--version`, `-v` - Show the CLI version
- `--base-url` - Use a custom API backend URL. HTTPS is required except for
  `localhost` or literal loopback IP addresses such as `127.0.0.1` and `::1`.
  The same rule applies to `OPENAI_BASE_URL`. For authenticated HTTP, the CLI
  connects directly to loopback without a proxy. It tries `127.0.0.1` and
  then `::1` for `localhost`. Use a literal IP to select one address.
- `--header`, `-H` - Add a literal request header as `Name: Value`; repeat for multiple headers
- `--format` - Change the output format (`auto`, `text`, `explore`, `json`, `jsonl`, `pretty`, `raw`, `yaml`); `auto` selects readable text unless extracting data
- `--format-error` - Change the stderr error format (`auto`, `text`, `explore`, `json`, `jsonl`, `pretty`, `raw`, `yaml`); `auto` selects readable summaries unless extracting error data
- `--transform` - Transform the data output using [GJSON syntax](https://github.com/tidwall/gjson/blob/master/SYNTAX.md)
- `--transform-error` - Transform the error output using [GJSON syntax](https://github.com/tidwall/gjson/blob/master/SYNTAX.md)

## Request headers

Use `--header` or `-H` before or after a resource command:

```sh
openai --header 'X-Trace-ID: example-123' models list \
  -H 'X-Client-Label: local,manual'
```

Values are literal: commas and colons are preserved, and `@` prefixes do not
read files. Surrounding spaces and tabs are trimmed from values. `-H 'X-Example:'`
sends an empty value. If a name is repeated, the last value wins regardless of
case, overriding default and endpoint-specific headers. Headers managed by the
HTTP transport, such as `Host` and `Content-Length`, retain the transport's
behavior. Supplied header values are hidden in help and redacted in debug logs.

For credential-bearing headers, have a secret manager or trusted launcher set
`OPENAI_CUSTOM_HEADERS` directly in the CLI's environment. This keeps credentials
out of command arguments and avoids typing literal secrets into shell history.
The variable accepts one `Name: Value` entry per line. For example, with
non-sensitive values:

```sh
export OPENAI_CUSTOM_HEADERS='X-Trace-ID: example-123
X-Client-Label: local,manual'
openai models list
```

`--header` and endpoint-specific header flags override matching environment
entries. Environment header values are also redacted in debug logs. Use
`OPENAI_API_KEY` and `OPENAI_ADMIN_KEY` for standard API and admin authentication.

## Mutual TLS

Use an Admin API key with `api.mtls.read` to list and inspect certificates.
Uploading, renaming, activating, deactivating and deleting certificates require `api.mtls.write`.
See the [mutual TLS guide](https://developers.openai.com/api/docs/guides/mutual-tls) for permissions and certificate requirements.

### Check certificate status

An upload registers a CA certificate. Activation is a separate operation.
The upload receipt shows the organization activation state when the API returns it.
If the API omits that state, the CLI shows `not reported`.

Check both scopes. Replace `proj_example` with the intended project ID.

```sh
openai admin certificates list
openai admin projects certificates list --project-id proj_example
```

An activation request does not test mTLS enforcement.
If the CLI cannot confirm activation, check the applicable list before retrying.
Use `--format json` for returned records or `--format raw` for the activation response envelope.

### Verify client authentication

Use a dedicated test project. Activation affects all clients in the selected scope.
After activation, send a read request with the project API key and a trusted client certificate.
Repeat the request without a client certificate and check for `certificate_required`.
An active certificate can appear in the list before all requests reflect the change.
If the results disagree, repeat the read checks before continuing.

During CA rotation, verify that both clients work before deactivating the old CA.
Then confirm that the replacement still works.
Check that a client trusted only by the old CA receives `certificate_verification_failed`.

Provide the client certificate and private key as separate PEM files.
Put the leaf certificate first in the certificate file, followed by any required intermediate certificates.

```sh
export OPENAI_MTLS_CLIENT_CERT_FILE=/run/secrets/openai/client-chain.pem
export OPENAI_MTLS_CLIENT_KEY_FILE=/run/secrets/openai/client.key
export OPENAI_BASE_URL=https://mtls.api.openai.com/v1

openai files list
```

Both mTLS files must be configured together. Keep the private key in a
permission-restricted file; do not put private-key contents directly in command
arguments or environment variables. The CLI does not automatically select an
mTLS endpoint, so configure `OPENAI_BASE_URL` or `--base-url` explicitly. HTTP
and SOCKS proxies remain supported, but HTTPS proxies are rejected to prevent
presenting the client certificate during the proxy's own TLS handshake.

## Text and structured request values

If a flag has a matching `-structured` flag, its ordinary form sends exactly the text you supply.
For example, `responses create --input 'Translate: hello'` sends a string.
This also applies to completion prompts and stop sequences, embedding inputs, and vector store search queries.
Run `openai help --all responses create` to see which flags support both forms.
Other flags keep their existing parsers.
Use that flag to parse JSON or YAML, including explicit nulls:

```sh
openai responses create --model MODEL --input 'Translate: hello'
openai responses create --model MODEL --input-structured '[{"role":"user","content":"hello"}]'
openai responses create --model MODEL --input-structured null
```

Do not combine a flag with its `-structured` alternative in one command.
The CLI rejects that combination before reading sources, regardless of argument order.
Whole-request JSON/YAML preserves its types and existing trust policy in both input modes.
In a nullable string field, `"null"` sends text and `null` sends a JSON null.
Use unquoted `true` and `false` for nested Boolean fields.
The CLI rejects quoted Booleans in those fields before sending the request.

### Script compatibility

**This default change breaks scripts that relied on implicit JSON/YAML conversion for text-capable operands.**
Migrate those operands to `-structured`, or select legacy parsing for the process.
Pin a CLI version that supports this contract; older binaries can ignore the setting.

`OPENAI_CLI_INPUT_MODE` accepts `literal` or `legacy`.
An unset setting selects `literal`.
The CLI captures the setting before argument parsing; invalid values fail.
Legacy mode restores the original parser, including parsing ordinary operands before file expansion.
Explicit `-structured` flags override legacy mode for their operands.

```sh
OPENAI_CLI_INPUT_MODE=legacy openai responses create --model MODEL --input '[{"role":"user","content":"hello"}]'
OPENAI_CLI_INPUT_MODE=literal openai responses create --model MODEL --input 'Translate: hello'
```

Only processes that inherit the setting use it.
Configure containers, SSH sessions, and environment-clearing launchers separately.
An explicit `literal` assignment overrides inherited `legacy` for that process.

## Preview a request offline

Add `--dry-run` to check a request before sending it. These examples need no API key.

```sh
openai responses create --input "Translate: hello" --max-output-tokens 80 --dry-run
openai chat completions create --request-file request.yaml --dry-run
openai responses input-tokens count --input "Hello" --dry-run --format json
```

The CLI applies the same input parsing, flag overrides, local validation and defaults as a live request.
It reads referenced files and stdin. Use `OPENAI_UNTRUSTED_STDIN=true` for untrusted pipelines.
The preview stops before API dispatch. Only the server can check permissions, model availability and API-specific constraints.

The JSON preview includes the HTTP method, relative API path and redacted body.
It shows the default Responses model, selected numeric and Boolean controls, and explicit nulls.
It masks other strings, arrays and objects, including prompts, custom model names and metadata.
It counts undeclared fields in `additional_redacted_fields` and omits their names, headers and the base URL.
Use `--format json` for compact output. Omit response extraction and saving options.

Remove `--dry-run` to send a request. The CLI reads its inputs again.
To send a help or preview switch as literal text, attach it to the option with
`=`, as in `--input=--dry-run` or `--prompt=--help`. Quoting alone still leaves
a separate token that the CLI rejects to prevent accidental requests.

## Whole-request input and retries

Use `--request-file PATH` for a JSON or YAML request object with `responses create`,
`responses input-tokens count`, `chat completions create` and `decisions create`.
[`chat completions export`](stored-completion-export.md) also accepts filter objects this way.

**Use `--request-file -` in pipelines.** Automatic detection can skip an idle pipe
before the producer writes, omitting request settings or export filters.
With `--request-file -`, the CLI waits for **EOF**, even after a complete JSON
object. The producer must close its output. The CLI buffers the full input before
validation. There is no input-read timeout flag. Use your process supervisor to
bound the invocation if needed. HTTP timeouts do not cover input reading.

[`decisions create`](decisions-playground.md) treats `@` strings in the request document literally. Explicit flags retain their usual file syntax.
Use `--image PATH` once per missing image in the saved request. List input images first, then question images.

- **`responses create`** uses the SDK default of up to two retries for eligible
  failures. Retries resend the prepared body without rereading stdin or rerunning
  the producer; they do not resume an interrupted response event stream.
- **`batches submit`** disables SDK retries for upload and creation. Its
  `--wait-timeout` applies only to local waiting after creation. Follow the
  [recovery guidance](batches.md#prepare-and-submit) before repeating a failed submission.

A lost response can leave the remote outcome unknown. Neither stopping the local
process nor disabling retries guarantees that the operation did not execute.

## Passing files as arguments

Ordinary text operands retain `@myfile.ext`, `@-`, and escaped `\@` source syntax.
File and stdin text remains text in literal mode.
The CLI resolves each source once.

Binary upload flags use plain paths. For example, use `files upload --file "upload space.txt" --purpose user_data`.
Here, `--file "@upload space.txt"` names an actual file starting with `@`; it does not expand another file reference.
See [working with files](files.md).

```bash
openai <command> --arg @abe.jpg
```

Explicit structured flags also accept file and stdin sources:

```bash
openai responses create --model MODEL --input-structured @input.json
printf '%s' '[{"role":"user","content":"hello"}]' | openai responses create --model MODEL --input-structured @-
```

The CLI resolves the source as text before parsing JSON or YAML.
Strings inside the parsed value remain data, including strings beginning with `@` or `\@`.
For example, `--input-structured '"@notes.txt"'` sends the string `@notes.txt`.

Trusted whole-request JSON/YAML retains its existing embedded-reference handling:

```bash
openai responses create <<YAML
model: MODEL
input: "@notes.txt"
YAML
```

When piping JSON or YAML from an untrusted source, enable untrusted-stdin mode:

```bash
untrusted-producer | OPENAI_UNTRUSTED_STDIN=1 openai <command> --file ./upload.txt
```

In this mode, values supplied through stdin are treated as literal data: `@`,
`@file://`, and `@data://` references in request bodies, headers, and query
parameters do not read local files. File-upload parameters must be provided
explicitly as command-line flags. Explicit flags retain their normal file
behavior and take precedence over values supplied through stdin. Leave
`OPENAI_UNTRUSTED_STDIN` unset when using trusted heredocs or other trusted
piped input that intentionally references local files.

If you need to pass a string literal that begins with an `@` sign, you can
escape the `@` sign to avoid accidentally passing a file.

```bash
openai <command> --username '\@abe'
```

### Explicit encoding

For JSON endpoints, the CLI tool does filetype sniffing to determine whether the
file contents should be sent as a string literal (for plain text files) or as a
base64-encoded string literal (for binary files). If you need to explicitly send
the file as either plain text or base64-encoded data, you can use
`@file://myfile.txt` (for string encoding) or `@data://myfile.dat` (for
base64-encoding). Note that absolute paths will begin with `@file://` or
`@data://`, followed by a third `/` (for example, `@file:///tmp/file.txt`).

```bash
openai <command> --arg @data://file.txt
```

## Update notices

Upgrades are manual by default. Use `openai updates enable` to enroll a supported private installation.
Use `openai updates disable` to stop future automatic upgrades. Both commands remember your choice for that installation.
See [automatic updates](automatic-updates.md) for setup, release verification, and exact-version pins.

In manual mode, bare `openai` checks for newer stable releases when stdin, stdout, and stderr are terminals.
It adds a plain-text notice below help, at most once every seven days.
Explicit help, commands, completion, CI, and redirected streams skip the check entirely.

The notice includes an update command when the CLI can verify its installation method.
Verified Homebrew installations check the official Homebrew cask.
When that cask has a newer version, the notice gives `brew update && brew upgrade --cask openai/tools/openai`.
Go commands require a verified binary, an available Go command, and an explicit matching `GOBIN`.
Custom `GOOS` or `GOARCH` settings select the installation guide instead.
Go upgrades to major version 2 or later also select the installation guide.
For installations that need the guide, the CLI waits for GitHub to publish a matching archive for the running platform.
Package-manager and Go installations retain their existing installation ownership.

Other installations check public GitHub release metadata. Both checks run without API credentials, at most once daily.
Checks respect `HTTPS_PROXY` and `NO_PROXY`, including their lowercase forms.
Update discovery waits at most 200 milliseconds. Failed checks remain silent.
Set `OPENAI_CLI_NO_UPDATE_CHECK=1` to disable checks and notices.
