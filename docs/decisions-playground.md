# Replay a Decisions Playground request in the CLI

Decisions answers classification questions about text or images. For example, it can route a support ticket, flag damage, and score severity in one request.

1. Open the [Decisions Playground](https://platform.openai.com/decisions) and configure a decision.
2. Open **Code** and select **JSON** in **View code**.
3. Click **Copy code**.
4. Paste the JSON into `request.json`.
5. Configure `OPENAI_API_KEY` with a key for the same project.
6. Replay the request in Bash or Zsh. Use the [PNG steps](#replay-an-exported-png) for an export with a PNG placeholder.

Replaying sends the saved request to the API, including any text or images, and may incur usage charges. Review it before running.

```bash
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request.json
```

The shell reads the saved request from disk. `OPENAI_UNTRUSTED_STDIN=true` keeps strings starting with `@` literal.

## Replay an exported PNG

Playground can export an uploaded PNG as `data:image/png;base64,...`. The `...` stands for the missing image bytes.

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

image = image_path.read_bytes()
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
with TemporaryDirectory(dir=output_path.parent) as temp_dir:
    staged_path = Path(temp_dir) / "request.json"
    try:
        with open(staged_path, "xb", opener=private_opener) as output:
            output.write(candidate.encode("utf-8"))
    except OSError:
        raise SystemExit("Could not write the temporary request file.")
    os.link(staged_path, output_path)

PY
```

After the command succeeds, replay `request-with-image.json`.

```sh
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request-with-image.json
```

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

Replay the sample in Bash or Zsh.

```sh
OPENAI_UNTRUSTED_STDIN=true openai --format json decisions create < request.json
```

The `answers` array follows the question order. If you named a question, its answer includes that `name`.
For the routing question, read `answers[0].choice`. Check `answers[0].type` first because the model can refuse a question.

See the [Decisions API guide](https://developers.openai.com/api/docs/guides/decisions) for answer types and supported inputs.
