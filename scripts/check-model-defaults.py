#!/usr/bin/env python3
"""Verify the automatic CLI model choices against fresh public OpenAI guidance."""

from functools import lru_cache
import hashlib
import json
from pathlib import Path
import re
import subprocess
import sys
from urllib.request import Request, urlopen


SITE = "https://developers.openai.com/"
DOCS = SITE + "api/docs/"
RESPONSES = DOCS + "guides/model-selection.md"
SPEECH = DOCS + "guides/text-to-speech.md"
IMAGE = DOCS + "guides/image-generation.md"
TRANSLATION = DOCS + "guides/realtime-translation.md"
CAPTIONS = SITE + "cookbook/examples/voice_solutions/realtime_translation_guide/readme.md"
CAPTION_EVENTS = SITE + "api/reference/resources/realtime/translation-client-events.md"
DEPRECATIONS = DOCS + "deprecations.md"
INVENTORY = Path("internal/modeldefaults/defaults.go")
MODEL_ID = r"[a-z0-9][a-z0-9.-]*"
TRANSLATION_LINK = re.compile(
    r"(\]\(https://github\.com/openai/openai-cookbook/(?:blob|tree)/)([0-9a-f]{40})"
    r"(?=/(?:examples/voice_solutions|images)/realtime_translation_guide/)"
)

# Review changes to model advice even if the source retains an older recommendation.
REVIEWED_GUIDANCE = {
    RESPONSES: "52444c7fb6d06d31d6e73a64ee2851c48d78eaaeee9cc58c1e70a52522456650",
    SPEECH: "9916dac08145261fb301507140308688977ec98ef733f6433480bf28e42288fa",
    IMAGE: "33ccc40a4a7f8e318be32f769990ae07c64896064c5b5e6a9f676986d9b89c77",
    TRANSLATION: "72151611b657f702a6fc305a50ce3653ef67cc784907a5fdba01dfd9dd997932",
    CAPTIONS: "7963a025ca3430ca76611a8babeb71c7dac4613614c4b72185e08d4127e72066",
}


def guidance_digest(url, page):
    prose = re.sub(r"^```[^\n]*\n.*?^```[ \t]*$", "", page, flags=re.MULTILINE | re.DOTALL)
    if url == CAPTIONS:
        # Each Cookbook build repins the demo and image links to one repository commit.
        # Ignore that shared revision, keeping mixed revisions and path changes visible.
        revisions = {match[2] for match in TRANSLATION_LINK.finditer(prose)}
        if len(revisions) == 1:
            prose = TRANSLATION_LINK.sub(r"\g<1>" + "0" * 40, prose)
    # New recommendations may use unfamiliar wording or an entirely new model family.
    return hashlib.sha256(" ".join(prose.split()).encode()).hexdigest()


def verify_reviewed_guidance(read, reviewed):
    for url, recorded in reviewed.items():
        fresh = guidance_digest(url, read(url))
        if fresh != recorded:
            raise ValueError(f"Model guidance changed. Review {url} before recording its new digest {fresh}")


@lru_cache(maxsize=None)
def fetch(url):
    request = Request(url, headers={"Accept": "text/markdown", "Cache-Control": "no-cache"})
    with urlopen(request, timeout=20) as response:
        if response.url != url or response.headers.get_content_type() != "text/markdown":
            raise ValueError(f"Expected the official Markdown page at {url}")
        return response.read().decode("utf-8")


def unique(pattern, text, source):
    matches = set(re.findall(pattern, text, re.MULTILINE))
    if len(matches) != 1:
        raise ValueError(f"Expected one unambiguous match in {source}")
    return matches.pop()


def runtime_models(source):
    # Read the entire runtime inventory so new roles require matching guidance.
    code = re.sub(r"//[^\n]*", "", source).strip()
    block = re.fullmatch(r"package modeldefaults\s+const\s*\(([^()]*)\)", code)
    if not block:
        raise ValueError(f"Unrecognized model declarations in {INVENTORY}")
    models = {}
    for line in block[1].strip().splitlines():
        match = re.fullmatch(r'\s*(\w+)\s*=\s*"(' + MODEL_ID + r')"\s*', line)
        if not match or match[1] in models:
            raise ValueError(f"Invalid model declaration in {INVENTORY}")
        models[match[1]] = match[2]
    return models


def image_recommendation(guide):
    # Older examples remain on the same page. Follow the link for new integrations.
    section = unique(r"For new integrations, use \[[^\]]+\]\(#([\w-]+)\)", guide, IMAGE)
    headings = list(re.finditer(r"^(#{1,6}) (.+)$", guide, re.MULTILINE))
    for i, heading in enumerate(headings):
        slug = re.sub(r"[^\w -]", "", heading[2].lower()).replace(" ", "-")
        if slug == section:
            end = next((h.start() for h in headings[i + 1:] if len(h[1]) <= len(heading[1])), len(guide))
            return unique(r"\[[^\]]+\]\(https://developers\.openai\.com/api/docs/models/(" +
                          MODEL_ID + r")\) for detailed visual work", guide[heading.end():end], IMAGE)
    raise ValueError(f"Missing recommended image model section in {IMAGE}")


def retirement_rows(page):
    affected_headers = {"model / system", "affected model", "affected model or feature", "affected feature or endpoint"}
    replacement_headers = {"recommended replacement", "listed replacement"}
    columns = None
    for line in page.splitlines():
        if not line.startswith("|"):
            columns = None
            continue
        row = line.rstrip().removeprefix("|").removesuffix("|")
        cells = [cell.strip() for cell in re.split(r"(?<!\\)\|", row)]
        headers = [cell.lower() for cell in cells]
        if "shutdown date" in headers:
            affected = [i for i, header in enumerate(headers) if header in affected_headers]
            replacement = [i for i, header in enumerate(headers) if header in replacement_headers]
            if len(affected) != 1 or len(replacement) != 1:
                raise ValueError(f"Unrecognized retirement table columns in {DEPRECATIONS}")
            columns = affected[0], replacement[0]
        elif columns is not None and not all(re.fullmatch(r":?-+:?", cell) for cell in cells):
            affected, replacement = columns
            if max(columns) >= len(cells):
                raise ValueError(f"Incomplete retirement table row in {DEPRECATIONS}")
            yield cells[affected], cells[replacement]


def retirements(rows):
    # Only the affected model column denotes a retirement. Replacements can be current.
    deprecated = set()
    for affected, _ in rows:
        deprecated.update(re.findall(r"(?<![\w.-])(" + MODEL_ID + r")(?![\w.-])", affected))
        deprecated.update(re.findall(r"\b(v1/[\w/-]+)", affected))
    if not deprecated:
        raise ValueError(f"Missing model retirement data in {DEPRECATIONS}")
    return deprecated


def recommended_replacement(rows, original):
    replacements = set()
    for affected, replacement in rows:
        if original in re.findall(r"`(" + MODEL_ID + r")`", affected):
            match = re.fullmatch(r"`(" + MODEL_ID + r")`", replacement)
            replacements.add(match[1] if match else None)
    if len(replacements) != 1 or None in replacements:
        raise ValueError(f"Expected one unambiguous replacement for {original} in {DEPRECATIONS}")
    return replacements.pop()


def check_caption_field(page, model):
    # Translation accepts a nested transcriber, not a standalone transcription request.
    documented = set()
    for block in re.findall(r"```json\s*\n(.*?)\n```", page, re.DOTALL):
        event = json.loads(block)
        if isinstance(event, dict) and event.get("type") == "session.update":
            audio_input = event["session"].get("audio", {}).get("input", {})
            if audio_input.get("transcription"):
                documented.add(audio_input["transcription"]["model"])
    if documented != {model}:
        raise ValueError(f"Could not confirm session.update input transcription at {CAPTION_EVENTS}")


def verify(models, read):
    responses = unique(r"^- For most API workflows, start with \*\*([A-Za-z0-9. -]+)\*\* at medium reasoning effort\.$",
                       read(RESPONSES), RESPONSES).lower().replace(" ", "-")
    speech = unique(r"Migrate to `(" + MODEL_ID + r")` using the\s+\[Realtime API\]", read(SPEECH), SPEECH)
    translation = unique(r"Use \[`(" + MODEL_ID + r")`\]\([^)]+\) when your application should translate",
                         read(TRANSLATION), TRANSLATION)
    deprecations = list(retirement_rows(read(DEPRECATIONS)))
    # Follow the explicit replacement for typed translation's original default.
    text_translation = recommended_replacement(deprecations, "gpt-5-mini")
    captions = unique(r"configure input transcription with `(" + MODEL_ID + r")`", read(CAPTIONS), CAPTIONS)
    recommendations = {
        "Responses": (responses, RESPONSES, ["v1/responses"]),
        "Speech": (speech, SPEECH, ["v1/realtime"]),
        "SavedImage": (image_recommendation(read(IMAGE)), IMAGE, ["v1/images/generations", "v1/images/edits"]),
        "Translation": (translation, TRANSLATION, ["v1/realtime/translations"]),
        "TranslationText": (text_translation, DEPRECATIONS, ["v1/responses"]),
        "TranslationTranscript": (captions, CAPTIONS, ["v1/realtime/translations"]),
    }
    if models.keys() != recommendations.keys():
        roles = ", ".join(sorted(models.keys() ^ recommendations.keys()))
        raise ValueError(f"Runtime and release guidance disagree about model roles: {roles}")
    retired = retirements(deprecations)
    for role, (recommended, guide, endpoints) in recommendations.items():
        model = models[role]
        if model != recommended:
            raise ValueError(f"{role} selects {model}; current guidance recommends {recommended}. See {guide}")
        if model in retired:
            raise ValueError(f"{role} selects deprecated {model}. See {DEPRECATIONS}")
        model_url = DOCS + "models/" + model + ".md"
        detail = read(model_url)
        if unique(r"^Model ID: `(" + MODEL_ID + r")`$", detail, model_url) != model:
            raise ValueError(f"Could not confirm model identity at {model_url}")
        statuses = re.findall(r"^Status:\s*(.+)$", detail, re.MULTILINE)
        if any(status.strip().lower() not in {"active", "generally available"} for status in statuses):
            raise ValueError(f"{role} selects a model with an inactive or unrecognized status. See {model_url}")
        for route in endpoints:
            if route in retired:
                raise ValueError(f"{role} uses deprecated endpoint {route}. See {DEPRECATIONS}")
            if role == "TranslationTranscript":
                check_caption_field(read(CAPTION_EVENTS), model)
            else:
                route_pattern = r"^\|[^|]+\|\s*`" + re.escape(route) + r"`\s*\|\s*([^|]+?)\s*\|$"
                if unique(route_pattern, detail, model_url) != "Supported":
                    raise ValueError(f"{model} lacks documented support for {route}. See {model_url}")
        print(f"{role}: {model} ({', '.join(endpoints)}) {guide}", flush=True)


if __name__ == "__main__":
    try:
        verify(runtime_models(INVENTORY.read_text()), fetch)
        verify_reviewed_guidance(fetch, REVIEWED_GUIDANCE)
        subprocess.run([sys.executable, "-I", "scripts/ci/verify_model_requests.py"], check=True)
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"Model default verification failed: {error}")
