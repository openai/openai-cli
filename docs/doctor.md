# Troubleshoot the CLI with doctor

Start with `openai doctor`. It checks local configuration without network access, stdin, or changes to your settings.
Use one optional check at a time.

```sh
openai doctor
openai doctor --format json
openai doctor --network  # Try a direct TCP connection without credentials
openai doctor --online   # Send one model list request with your API credential
openai doctor --status   # Read the public status summary without an API credential
```

## Find an unexpected override

Doctor uses the same configuration sources as [authentication status](auth-status.md).
It shows which source supplied each setting and which other sources were present.
It omits profile names, IDs, URLs, header values, and credentials.

- A nonempty `--base-url` overrides `OPENAI_BASE_URL`. An empty flag leaves the environment setting in effect.
  Unset `OPENAI_BASE_URL` to restore the default endpoint. An explicitly empty environment value fails the check.
- `--profile` overrides `OPENAI_PROFILE`. An empty selector bypasses the saved default.
- Organization and project settings can come from literal headers, flags, environment variables, the selected profile, or `OPENAI_CUSTOM_HEADERS`.
  Doctor checks saved IDs only when they remain effective.
- An explicit Authorization header overrides the API key. An empty Authorization header can disable authentication.
  Check the reported source before you replace a key.

For example, `Project source: --header overrides --project, OPENAI_PROJECT_ID` means the header selected the project.
Remove that header override to use `--project`.
Use `openai auth status` to inspect context values locally. Use `openai help setup` for credential setup.

## Choose a network check

Remote endpoints require HTTPS. HTTP on `localhost` or a loopback IP address produces a warning.
Doctor rejects hostnames containing configured credentials before dialing.

`--network` attempts a direct TCP connection to the selected host and port with a three-second timeout.
It can use DNS. It bypasses proxies and sends no HTTP request or credentials.
A connection establishes only TCP reachability.

**Check that you trust the configured endpoint before using `--online`.**
Doctor sends your API credential and configured request headers to that endpoint.
It uses the CLI's SDK, proxy, TLS, and mutual TLS configuration.
Authenticated loopback HTTP bypasses proxies. Mutual TLS requires an explicit HTTPS endpoint and regular certificate and key files.
Doctor rejects URL user information, queries, fragments, detected credentials in paths, and method or route override headers.
It suppresses HTTP debug logs, including response bodies and headers.

Doctor requests [List models](../api_reference/openapi.transformed.yml#L9385) once, without redirects, retries, or pagination.
It appends `models` to the configured base path. The default request is `GET /v1/models`.
The network deadline is five seconds. Doctor inspects up to 1 MiB of response data, with one additional byte to detect overflow.
This budget applies only to doctor.

Success requires HTTP 200 and a complete JSON object with `"object":"list"` and a `data` array.
An empty array is valid. Each item needs a nonempty string ID and must identify a model if it specifies an object type.
Login pages, malformed JSON, ambiguous fields, and oversized responses leave the result inconclusive.
Success confirms only that this endpoint returned a model list for this request.
It does not establish identity, other permissions, inference access, available quota, or service health.
Doctor never runs the [organization audit](organization-audit.md) or falls back to the Admin key.

## Check public status

`openai doctor --status` fetches the public OpenAI status summary. It uses a
separate client, a five-second deadline, and a one-MiB response limit; it
does not follow redirects or send API credentials, profile headers, cookies,
or client certificates. Standard proxy environment variables can apply.

The report counts ongoing incidents, in-progress and scheduled maintenance,
and notices. `no_events` means none were reported in the summary, not that
every API, account, or workload is healthy. `events_reported` is a warning,
including for future maintenance or notices; consult https://status.openai.com/
for affected components and details. The public summary is aggregate and may
be cached. An unavailable or invalid summary is unknown and returns exit 1.


## Read the report in scripts

Use `--format auto` (the default), `text`, or `json`.
Interactive auto mode adapts to terminal width and respects `NO_COLOR`.
Redirected auto output and explicit text show one line per check, followed by source lines.

JSON retains `offline` and the four ordered checks for configuration, API credential, transport, and direct TCP.
Each check retains `name`, `status` (`ok`, `warning`, `error`, or `skipped`), and `detail`.
The new `sources` object contains `profile`, `base_url`, `api_credential`, `organization`, and `project`.
Each entry gives the effective `source`, with optional `empty` and `overrides` fields.
The label `profile` indicates a saved value. The label `unset` means the CLI supplied no setting.

Only `--online` appends the `online` check. It reports `operation`, `reason`, and `http_status` when available.
`--status` appends `service_status` with a `reason` and, for a valid response,
`status_summary` numeric counts. HTTP status is included when available.
A proxy can return a status before the request reaches the API.
`offline: false` means you requested a network check. Check its status to see whether it ran.

| Online reason | Meaning or next step |
| --- | --- |
| `listed` | The model list read succeeded. |
| `not_configured` | Doctor skipped the request. Configure an API credential. |
| `authentication` | HTTP 401 alone does not identify the cause. Review the credential source, the selected organization and project, and any applicable access or IP policies. |
| `denied` | Check model read access for the selected project and organization. |
| `unsupported` | Check the API base path and whether this endpoint supports model listing. |
| `rate_limit_or_quota` | HTTP 429 alone does not identify the cause. Check rate limits, remaining quota, and spend limits before retrying. |
| `server` | Check the endpoint status and retry later. |
| `dns`, `connection`, `proxy`, `tls`, `redirect`, `timeout` | Follow the transport guidance in `detail`. |
| `inconclusive` | Doctor could not confirm a model list. Check the route and proxy. |

Warnings alone return exit status 0. Invalid configuration returns 1 before doctor writes a report.
A failed TCP check or any unconfirmed requested online or status check returns 1 after printing the report on stdout.
This includes a skipped online check when no API credential is configured.
With `--format json`, stderr contains a separate JSON diagnostic with a `message` field by default.
Use `--format-error text` for plain diagnostics. Cancellation and output failures also return a nonzero status.
