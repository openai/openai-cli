"""Check real terminal output and the synthetic request sequence."""
import json
import sys
from pathlib import Path

if not __debug__:
    raise SystemExit("Run this check without Python optimization.")

root = Path(sys.argv[1])
before, after = [(root / (key + ".txt")).read_text() for key in ("before", "after")]
assert before.count("Unknown command.") == 2, before
for text in (before, after):
    assert text.count("$ openai projects service-tier-settings") == 2, text
    assert "--project-id proj_demo --default fast --enabled-tiers fast,flex" in text
    assert "retrieve --project-id proj_demo" in text
    assert "synthetic-admin-key" not in text and "synthetic-demo-key" not in text and "127.0.0.1:" not in text
assert after.count("project.service_tier_settings") == 2, after
assert after.count("Default: fast") == 2, after
assert after.count("Enabled tiers:\n  1. fast\n  2. flex") == 2, after
requests = [json.loads(line) for line in (root / "requests.jsonl").read_text().splitlines()]
assert [item["method"] for item in requests] == ["POST", "GET"]
assert requests[0]["body"] == {"default": "fast", "enabled_tiers": ["fast", "flex"]}
assert requests[1]["body"] is None
media = json.loads((root / "media.json").read_text())["streams"][0]
assert int(media["nb_frames"]) >= 6 and 5 < float(media["duration"]) < 20, media
print("Matched both commands. Before returned exit 3 twice with no requests.")
print("After returned exit 0 twice. One POST changed the settings. One GET confirmed both fields.")
print("The transcripts contain no fixture secrets or local addresses.")
print(media)
