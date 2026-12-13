# Create and replay Decisions in the CLI

Decisions answers classification questions about text or images. For example, it can route a support ticket, flag damage, and score severity in one request.

## Edit in the terminal

Run `openai decisions` in an interactive terminal to start a new request.
Use `openai decisions --help` for the command list.

```sh
# Start with a local image
openai decisions edit --image photo.png

# Review an exported request with one missing image
openai decisions edit --request-file request.json --playground-image photo.png

# Open two requests and switch between them
openai decisions edit --request-file first.json --request-file second.json
```

1. Press Enter to select the suggested model. You can also supply `--model`.
2. Select **Input** to enter text, or **+ Input image** to attach a file.
3. Use the arrow keys on **Type** to select choice, predicate or score.
4. Enter the question and any choices or score levels.
5. Press Ctrl+R to review the request.
6. Press `y` to send it once. API charges may apply.

Tab and Shift+Tab move between fields. Enter edits or applies a value. Esc cancels an edit.
Use `n` to add a question. Switch questions with `[` and `]`.
Press Ctrl+D to remove the selected image or option. Ctrl+Up and Ctrl+Down reorder options.

Press `p` outside a text field to enlarge a picture. Use the arrow keys to switch pictures.
The editor uses colored terminal cells for PNG, JPEG and WebP previews. Narrow terminals show pictures in the enlarged view.
With color disabled, the editor shows filenames. It never downloads remote images.

Press `c` on the review or results screen to inspect the replay command.
It can include your input text and local paths. The command rereads files when you run it.
The editor sends the image bytes it loaded and leaves the original files unchanged.
Press `i` to inspect input JSON with image bytes omitted. Press Enter on the results screen to inspect output JSON.
Use Up and Down to scroll. Press `b` to go back, `e` to edit a result, or `q` to finish.

Ctrl+N starts another request in the same session. Number keys 1 through 9 select open requests.
Left and Right switch requests outside text fields and the **Type** selector.
With multiple exports, supply missing images in file order. Each request needs its own review and confirmation.
The editor keeps one result per request until you edit it. Closing the editor discards the session.

The editor supports one user input, text choices and labeled score levels.
Use `decisions create` for other request shapes, scripts and machine-readable output.

## Replay a Playground request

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

Playground can export an uploaded PNG as `data:image/png;base64,...`. The `...` stands for the missing image bytes.

Pass the original file for each placeholder. The CLI inserts the bytes in memory and leaves the export unchanged.

```sh
openai decisions create --request-file request.json --playground-image image.png
```

Match **input images first**, in message and content order. Then match **instruction images** in question and instruction order.
For example, supply an input photo first and a reference image from the question second.

```sh
openai --format json decisions create --request-file request.json \
  --playground-image photo.png --playground-image reference.png
```

Use local PNG, JPEG or WebP files matching the exported media types. The CLI checks their signatures.
Keep each file unchanged until replay finishes. The CLI stops if it detects a change during encoding.
Skip complete URLs and embedded images. The CLI stops before sending if the number of files differs from the placeholder count.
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
