# Repository layout

The CLI separates handwritten application code from generated output by directory.
This repository ships the `openai` executable; its Go packages are implementation
details, not a supported library API.

## Ownership

| Path | Ownership and responsibility |
| --- | --- |
| `cmd/openai/` | Handwritten startup, invocation, process exit, and executable tests. |
| `generated/commands/` | Castiron API commands, runtime bindings, and generated tests. |
| `scripts/castiron/generated-files.json` | Castiron-generated ownership inventory. |
| `generated/tokenizer/` | Unicode tables and packed vocabularies. See [regeneration instructions](../../internal/tokenizer/UNICODE.md). |
| `internal/app/` | Handwritten assembly, global request/output policy, invocation lifecycle, and ordered feature registration. |
| `internal/commands/` | Command-tree routing, aliases, shortcuts, help groups, and shared feature contracts. |
| `internal/commands/<feature>/` | Handwritten audio, images, files, batches, models, admin, tokenizer, Codex, and manpage workflows. |
| `internal/clihelp/` | Help rendering, command suggestions, and safe recovery guidance. |
| `internal/request/` | Request configuration, authentication, transport, headers, input decoding, and encoding. |
| `internal/input/` | Stdin classification, readiness, and borrowed-file input. |
| `internal/output/` | Rendering, transformations, streaming, paging, and output lifecycle. |
| `internal/terminal/` | Terminal presentation, escaping, process helpers, and platform adapters. |
| `internal/tokenizer/` | Handwritten tokenization engine. |
| `internal/testutil/` | Shared synthetic test fixtures. |
| `tests/cli/` | Handwritten contracts spanning commands and terminal behavior. |
| `tests/largepayload/` | Executable tests for large JSON responses and streaming events. |
| `scripts/` | Handwritten developer, build, and CI entrypoints, apart from the generated inventory above. |
| `docs/`, `api_reference/` | Documentation and the separate API-reference module. |

Generation provenance remains in `.castiron.stats.yml`, the ownership inventory in
`scripts/castiron/generated-files.json`, and the transformed API input in
`api_reference/openapi.transformed.yml`. These fixed-location artifacts are
exceptions to using `generated/` for generated output.

Fix Castiron-owned files through the authoritative schema or compiler and
regenerate. Do not hand-edit generated files or their manifest. The compiler-owned
generator replaces owned output and removes retired paths. Handwritten edits to
generated files are overwritten. Follow [the contributor guidance](../../CONTRIBUTING.md#generated-file-ownership)
and enforce ownership through code review and the ordinary SDK checks.

## Dependency direction

- The executable supplies the generated command tree to `internal/app.Run`.
- Application assembly connects features and shared policies in the existing order.
- Generated runtime bindings call application policy directly; there is no
  `pkg/custom` forwarding package.
- Feature packages use shared request, output, input, and terminal packages.
- Shared packages do not import application assembly or command features.
- Handwritten implementation packages do not import generated command definitions.
  Generated tokenizer data is available to the handwritten tokenizer engine.

`TestRepositoryLayout` checks retired paths and production imports across all
platform source files. Unit tests stay with their implementation. Handwritten
cross-package tests may exercise application assembly; generated tests stay with
their generated implementation. Use explicit functions and small contracts rather
than a generic plugin framework.

Reserve `list`, `ls`, and `list-*` names and aliases for read-only list actions.
Command assembly automatically selects the shared list viewer for those actions.
Pass the command context through the standard response or iterator output path. Nested commands inherit the same interactive and piped behavior.

The shared browser enables `c` automatically for records with a usable top-level string `id`.
List overview schemas declare the resource identifier in their first column, such as `group_id` for project groups.
Never infer an identifier from a rendered cell, nested object, or parent ID.
The future-command tests exercise ID copying through standard response and SDK iterator paths.

Ordinary list records inherit table columns from their scalar fields, including optional fields.
The terminal shows missing cells as `-` and explicit JSON nulls as `null`.
Resource-specific projections can safely summarize nested owners or apply stronger redaction.
Use labeled details for fields that cannot fit, ambiguous or sparse records, diagnostics,
and unfamiliar nested data. Examples include message bodies, audit actors and events,
provider configurations, run-step details, and failed batch counts.
Keep explicit formats and redirected output on their existing paths.
The command-tree terminal tests require a rendered table for every new standard list action.

Use `app.PrepareListIterator` for each SDK pager when an action prepares multiple lists or performs HTTP lookups before displaying them.
Pass the callback context to that pager's `ListAutoPaging` call. Use the command context for unrelated HTTP lookups.
The action can display the resulting iterators in any order.
Without this binding, the CLI returns an error when it cannot identify which pager owns a continuation.

The transparent Go wrapper `struct{ jsonview.Iterator[T] }` preserves pagination checks.
For a custom decorator, bind the concrete SDK pager with `PrepareListIterator`.
Embed the returned `app.PreparedListIterator[T]` to retain the API page boundaries when overriding `Next` or `Current`.
Forward its errors through `Err` and pass the decorated result to `ShowJSONIterator`.
The viewer reads a local producer one screen at a time, including when the action performs unrelated HTTP lookups.

## Compatibility and validation

Preserve command paths and aliases, flags, defaults, environment variables,
configuration and saved-file locations, stdout/stderr, exit status, completion,
cancellation, and platform support. Preserve large JSON and streaming payloads.
Keep the `go install` path, developer script entrypoints, and release artifacts
working. The separate `api_reference/go.mod` module remains separate.

For moves, compile all packages and run affected unit/entrypoint tests and platform
checks. For generator changes, verify ownership and repeat generation without
unexplained drift. Keep signing, CODEOWNER, merge-queue, and trusted-main controls
intact.
