# Generate and check a JSON schema

## Check a file for free

`openai schema check` reads one local file. It needs no API key and makes no requests.
Use it on a handwritten schema or after editing generated output.

```sh
openai schema check --file invoice.json
openai schema check --file invoice.json --format json
```

This example requires the invoice ID and the note key. The note value can be `null`.

```json
{
  "type": "object",
  "properties": {
    "id": { "type": "string" },
    "note": { "type": ["string", "null"] }
  },
  "required": ["id", "note"],
  "additionalProperties": false
}
```

An optional key can be absent. A required nullable key must appear, even when its value is `null`.
The helper rejects omitted requirements and never rewrites them. Review whether your application accepts this distinction.

## Generate a new file

**Generation sends one paid Responses request.** Check the configured endpoint before sending your description.
Replace `MODEL` with a Responses model that supports JSON mode. The CLI supplies no default model.
Cost depends on the model and token usage. The output token limit does not cap your total cost.
The same description can produce different schemas. Save the file you want to reuse.

```sh
openai schema generate --model MODEL \
  --description "An invoice with a required string ID and a required note that accepts a string or null" \
  --output invoice.json
```

The command sends your literal description and schema instructions with `store=false`.
It ignores piped input and treats `@file` as text. Shell history and process listings can expose command arguments.
Keep secrets out of descriptions. The helper suppresses HTTP debug dumps.
Start your description with text before any list markers. The CLI rejects descriptions that start with a dash.
Generation stops if a flag consumes a help, version or dry-run switch.
Use `openai schema generate --help` to inspect the command. Generation does not support `--dry-run`.

Use a project API key or a nonempty Authorization header for a trusted endpoint.
The CLI does not use the admin key as a fallback. A literal `--header` overrides inherited headers.
Local checks reject schemas that allow missing keys. Requests for optional keys can still incur charges.

By default, a candidate that fails local checks is not saved. Add `--keep-candidate` to save a completed, structurally valid JSON object at `--output` for editing. The CLI exits nonzero, explains the failed checks on stderr, and prints no success receipt. The file is an unvalidated model candidate; review its contents, edit it, then run `openai schema check --file invoice.json` for a free recheck.

The option never saves refusals, incomplete responses, malformed JSON, duplicate keys, non-object roots, or candidates above 256 KiB. Existing destination and protected-staging safeguards still apply. Inspect the destination after cancellation or any uncertain save before retrying.

The default output budget is 8192 tokens. Set `--max-output-tokens` to a decimal integer from 16 through 32768.
Model limits can differ. The helper allows 256 bytes for a model ID and 16 KiB for a UTF-8 description.
It allows two minutes for the request and 1 MiB for the response body.
It never follows redirects or retries automatically. Cancellation, timeouts and failed checks can still incur charges.

Choose a new file in a trusted, writable directory that supports hard links.
The helper rejects existing destinations, including dangling symlinks.
Before sending the request, it creates an empty private file and tests hard links in that directory.
It requires one completed assistant answer with one text part. Refusals, incomplete responses and errors stop generation.
After local checks pass, or a structurally valid rejected candidate is explicitly retained, the helper writes the original bytes to a separate private file.
It checks the file identity, permissions, link count and bytes before linking the file to the destination.
The link operation refuses an existing destination. The helper checks the saved file again after removing the staging name.
Another process can still change files between checks. The initial probe cannot guarantee a later save or cleanup.
If the CLI reports an uncertain save or cleanup failure, inspect the destination and any `.openai-schema-` files.
Review the result against your description, especially the fields and nullability.

## Verify the saved artifact

Run `openai schema check --file invoice.json` after editing. The same bytes receive the same local checks without another charge.
The generator asks [Responses](https://developers.openai.com/api/reference/resources/responses/methods/create) for JSON using `text.format.type=json_object`.
It does not send the resulting schema back to the API.

Before using the file, compile it with your application's schema validator.
For the example above, check these cases against the saved file.

| Invoice | Expected result | Reason |
| --- | --- | --- |
| `{"id":"INV-1","note":null}` | Accept | The note is present and nullable. |
| `{"id":"INV-1","note":"paid"}` | Accept | The note is a string. |
| `{"id":"INV-1"}` | Reject | The note key is missing. |
| `{"id":"INV-1","note":false}` | Reject | The note has the wrong type. |
| `{"id":"INV-1","note":null,"extra":0}` | Reject | The object contains an undeclared key. |

If the model chose different names, review the schema and adjust the examples before using them.
For Structured Outputs, set the following fields under `text.format` in a separate Responses request.

- Set `type` to `json_schema`.
- Give `name` a short identifier such as `invoice`.
- Set `schema` to the reviewed JSON object.
- Set `strict` to `true`.

That request can incur another charge. Local success cannot confirm model support or API acceptance.

## What the checks cover

The checker implements a conservative subset of the [Structured Outputs guide](https://developers.openai.com/api/docs/guides/structured-outputs).
JSON mode requests JSON syntax. The helper does not compile general JSON Schema or test API acceptance.
Models can impose additional restrictions. The API also supports some schemas outside this local subset.

- Supply one UTF-8 JSON object up to 256 KiB. Use unique keys and valid Unicode escapes.
- Use an object root. Each object needs `properties`, `additionalProperties: false` and every property exactly once in `required`.
- Use `string`, `number`, `integer`, `boolean`, `object` or `array`. Each array needs one `items` schema.
- For a nullable field, pair its type with `"null"`. A nullable string enum must also include JSON `null`.
- Use only distinct string choices in a nonempty `enum`, apart from that explicit `null`.
- The checker accepts string `title` and `description` annotations. Nested `anyOf` takes one or more inline alternatives.
- Inline all schemas. The checker rejects other keywords, including `$ref` and `$defs`. It never loads referenced files or URLs.
- The helper counts up to 10 schema levels, including the root, array items and alternatives.
  It limits raw JSON nesting to 48 containers.
- The checker allows 5000 properties, 1000 enum values and 120000 characters across property names and enum strings.
  An enum with more than 250 values allows up to 15000 string characters.

Diagnostics identify properties by their zero-based position in `required` to keep field names private.
For example, `root.property(required[1])` refers to the note in the example.

## Use the receipt in a script

Both commands write a receipt to stdout. Formats, `--transform` and `--raw-output` apply only to that receipt.
The schema stays in its file. The commands reject `-` as a file path.

```sh
openai schema check --file invoice.json --transform local_checks --raw-output
```

On success, `--format json` includes `status` (`saved` or `checked`), `bytes`, `local_checks` (`passed`) and `structured_outputs` (`unchecked`).
Use the exit status to detect failures. Diagnostics go to stderr.
The default paid request notice respects `--quiet` and machine-readable error output.
If the CLI cannot deliver an enabled notice, it stops before sending the request.
The CLI allows five seconds per write to a pipe, socket or terminal.
It limits final diagnostics on redirected stderr to two seconds. A closed or blocked stderr can prevent warnings.
If printing the receipt fails after a save, the CLI leaves the file in place and returns a failure status.
Inspect the destination before sending another paid request.
