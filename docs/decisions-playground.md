# Replay a Decisions Playground request in the CLI

Decisions answers classification questions about text or images. For example, it can route a support ticket, flag damage, and score severity in one request.

1. Open the [Decisions Playground](https://platform.openai.com/decisions) and configure a decision.
2. Open **Code** and select **JSON** in **View code**.
3. Click **Copy code**.
4. Paste the JSON into `request.json`.
5. Configure `OPENAI_API_KEY` with a key for the same project.
6. Check the export for [missing images](#replay-an-exported-png).

Review the request before running it. Replay sends text and images to the API and may incur usage charges.

```sh
openai decisions create --request-file request.json
```

Use `--format json` for scripts. Use `--request-file -` to read one JSON or YAML object through end of input.
Values in a Decisions request file stay literal, including strings starting with `@`.
Explicit flags override matching fields and retain their usual file syntax.

## Replay an exported PNG

Suppose your saved request asks whether a package looks damaged.
If you see `data:image/png;base64,...` in the JSON, Playground left out the photo.
Use `--image` to supply the original file. The CLI leaves your saved request unchanged.

Omit `--image` if the request already includes the photo or its URL.

```sh
openai decisions create --request-file request.json --image photo.png
```

Repeat `--image` for each missing image. List **input images first** in message order, then **question images** in instruction order.
For example, supply an input photo first and a reference image from the question second.

```sh
openai --format json decisions create --request-file request.json \
  --image photo.png --image reference.png
```

Use local PNG, JPEG or WebP files matching the exported media types. The CLI checks their signatures.
Keep each file unchanged until replay finishes. The CLI stops if it detects a change during encoding.
The CLI stops before sending if the number of files differs from the number of missing images.
Check the order yourself. The export omits filenames, so the CLI cannot distinguish two photos of the same type.

<details>
<summary>Older CLI versions without --request-file for Decisions</summary>

In Bash or Zsh, redirect a complete request. `OPENAI_UNTRUSTED_STDIN=true` keeps strings starting with `@` literal.

```bash
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request.json
```

Use Python 3 for one literal PNG placeholder in an `input_image` part of `input[].content[]`.
The helper recognizes `input_image` placeholders only when `image_url` starts with `data:image/` and ends with `;base64,...`.
Matching is case-sensitive. Check for other spellings before replay.
The helper rejects matching placeholders in `questions[].instructions[]`, even when JSON escapes hide them.
It also rejects escaped or ambiguous matches in `input`, duplicate keys, and numbers the parser cannot handle.
It preserves all other JSON bytes. The helper checks only the PNG signature.

The new request contains the image bytes. The helper never replaces an existing `request-with-image.json`.
Use a trusted private directory that supports hard links. The helper requests mode `0600` when creating the file.
Check inherited access control lists if your filesystem grants access beyond these mode bits.

Run this command in Bash or Zsh. Replace `image.png` with the path to the original PNG.

```sh
python3 - request.json image.png request-with-image.json <<'PY'
import base64
import json
import os
import sys
from decimal import Decimal, InvalidOperation
from pathlib import Path
from tempfile import TemporaryDirectory

def unique_object(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("Duplicate JSON member")
        result[key] = value
    return result

def reject_constant(_value):
    raise ValueError("Non-finite JSON number")

def parse_json(data):
    return json.loads(data, object_pairs_hook=unique_object,
                      parse_float=Decimal, parse_constant=reject_constant)

def image_placeholders(items, field):
    for item in items:
        if not isinstance(item, dict) or not isinstance(item.get(field), list):
            continue
        for part in item[field]:
            if not isinstance(part, dict) or part.get("type") != "input_image":
                continue
            url = part.get("image_url")
            if isinstance(url, str) and url.startswith("data:image/") and url.endswith(";base64,..."):
                yield part

def private_opener(path, flags):
    return os.open(path, flags, 0o600)

export_path, image_path, output_path = map(Path, sys.argv[1:])
try:
    original = export_path.read_bytes().decode("utf-8")
    request = parse_json(original)
except OSError:
    raise SystemExit("Could not read the saved request.")
except (ValueError, RecursionError, InvalidOperation):
    raise SystemExit("Check the request for invalid JSON, duplicate keys or unsupported numbers.")
if not isinstance(request, dict) or not isinstance(request.get("input"), list):
    raise SystemExit("Expected a request object with an input list.")
questions = request.get("questions", [])
if not isinstance(questions, list):
    raise SystemExit("Expected a list of questions.")
if any(image_placeholders(questions, "instructions")):
    raise SystemExit("This helper cannot fill image placeholders in question instructions.")

png_prefix = "data:image/png;base64,"
placeholders = list(image_placeholders(request["input"], "content"))
needle = json.dumps(png_prefix + "...")
if (len(placeholders) != 1 or placeholders[0]["image_url"] != png_prefix + "..."
        or original.count(needle) != 1):
    raise SystemExit("Expected one literal PNG placeholder in the request input.")

try:
    image = image_path.read_bytes()
except OSError:
    raise SystemExit("Could not read the original PNG.")
if not image.startswith(b"\x89PNG\r\n\x1a\n"):
    raise SystemExit("Use the original PNG file from the Playground.")
image_url = png_prefix + base64.b64encode(image).decode("ascii")
candidate = original.replace(needle, json.dumps(image_url), 1)
placeholders[0]["image_url"] = image_url
try:
    if parse_json(candidate) != request:
        raise ValueError("Unexpected replacement")
except (ValueError, RecursionError, InvalidOperation):
    raise SystemExit("Could not safely replace the PNG placeholder.")

os.umask(0o077)
try:
    with TemporaryDirectory(dir=output_path.parent) as temp_dir:
        staged_path = Path(temp_dir) / "request.json"
        with open(staged_path, "xb", opener=private_opener) as output:
            output.write(candidate.encode("utf-8"))
        try:
            os.link(staged_path, output_path)
        except FileExistsError:
            raise SystemExit("The output file already exists. Choose a new filename.")
except OSError:
    raise SystemExit("Could not finish writing the request. Check the output directory.")

PY
```

After the command succeeds, replay `request-with-image.json`.

```sh
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request-with-image.json
```

</details>

## Try it with a sample ticket

Save this example as `request.json`.

```json
{
  "model": "gpt-6-luna",
  "input": "@support The screen arrived cracked. Can I get a replacement?",
  "questions": [
    {
      "type": "choice",
      "name": "team",
      "instructions": "Which team should handle this ticket?",
      "choices": [{"value": "returns"}, {"value": "billing"}]
    },
    {
      "type": "predicate",
      "name": "damaged",
      "instructions": "Does the ticket report damage?"
    },
    {
      "type": "score",
      "name": "severity",
      "instructions": "How severe is the problem?",
      "levels": [{"label": "low"}, {"label": "high"}]
    }
  ]
}
```

Replay the sample and return the answers as JSON.

```sh
openai --format json decisions create --request-file request.json
```

The `answers` array follows the question order. If you named a question, its answer includes that `name`.
For the routing question, read `answers[0].choice`. Check `answers[0].type` first because the model can refuse a question.

See the [Decisions API guide](https://developers.openai.com/api/docs/guides/decisions) for answer types and supported inputs.
