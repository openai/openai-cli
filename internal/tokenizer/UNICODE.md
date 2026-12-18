# Pinned tokenization data

These encodings match the plain-text `encode_ordinary` behavior of OpenAI tiktoken 0.14.0.
They use Unicode 16.0.0 categories and whitespace.
Modern encodings use explicit contraction case-fold closures; legacy encodings preserve case-sensitive contractions.
Explicit regex classes keep results independent of the Go compiler's Unicode version.

The adapter extracts ordinary vocabulary bytes with `Decode` in `codec.ErrorModeNone` mode.
It builds immutable rank and fragment tables once per encoding.
The supported names are `o200k_base`, `cl100k_base`, `r50k_base`, and `p50k_base`.
`r50k_base` has ordinary ranks 0 through 50255.
`p50k_base` adds ranks 50257 through 50280 for runs of spaces.
Initialization verifies that its special-token gap at 50256 remains absent.
It then processes exact reference pre-tokenizer matches incrementally.
For all-ASCII input, the standard Go regexp engine matches the same ordered alternatives with ASCII character classes.
The final whitespace rule uses a byte scan to leave one space before the next non-space when the run has at least two bytes.
Any non-ASCII byte selects the full Unicode 16 matcher for the entire input.
Exact ranked pieces need no BPE construction.
Short unranked pieces use pkoukk/tiktoken-go v0.1.8 with an anchored match-all pattern.
Long unranked pieces use the same byte-pair ranks with a minimum tree that selects the leftmost pair on ties.
Both paths merge a complete pre-tokenizer match. Using the vocabulary codec's public encoder here would split it again using the host Unicode version.

Count retains no whole-input match or token list.
Both count and inspect verify complete source-byte reconstruction before returning success.
Special-token spellings remain ordinary text.
Library initialization uses no loader API, runtime download, or persistent cache.
The existing one-MiB input limit and synchronous worst-case CPU limitation remain.

Regenerate `generated/tokenizer/unicode16.go` from a local copy of the official Unicode 16.0.0 `UnicodeData.txt`.
Source: <https://www.unicode.org/Public/16.0.0/ucd/UnicodeData.txt>.
Required SHA-256: `ff58e5823bd095166564a006e47d111130813dcf8bf234ef79fa51a870edb48f`.
The generator validates that exact digest before parsing the file.
It requires no network or third-party package at generation time:

```sh
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off \
  go run scripts/generate-tokenizer-unicode.go \
  -data /path/to/UnicodeData-16.0.0.txt
```

Run this command from the repository root with its supported Go toolchain.
Create `generated/tokenizer/` first if it is absent. This directory contains only
tables emitted by the generator; the tokenizer implementation and tests remain
in `internal/tokenizer/`.
The generated file identifies its source digest and generator.
The embedded `LICENSES.txt` retains the Unicode, BPE, vocabulary, and dependency notices.
Vocabulary fingerprint tests use independently generated tiktoken 0.14.0 public decoder results.
