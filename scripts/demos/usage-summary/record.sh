#!/bin/bash
set -euo pipefail
if [[ $# != 5 ]]; then
  echo 'usage: record.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA OUTPUT_DIR' >&2
  exit 2
fi
here="$(cd "$(dirname "$0")" && pwd -P)"
source "$here/../capture_and_render.sh"
demo_prepare_capture "$here/../../.." "$1" "$2" "$3" "$4" "$5" "$here/server.py"
cp "$here/scene.sh" "$demo_runtime/scene.sh"
demo_window_size=65x18
demo_render_options=(--renderer resvg --font-family Menlo --font-size 21 --line-height 1.25
  --theme github-dark --fps-cap 20 --last-frame-duration 4)
{
  echo "before $demo_before_sha"
  echo "after $demo_after_sha"
  echo "Bash PTY, $demo_window_size, synthetic loopback API, isolated profiles"
  demo_capture_metadata
  python3 --version
} > "$demo_output/metadata.txt"
shasum -a 256 "$demo_before" "$demo_after" "$here/"{record.sh,server.py,scene.sh} \
  > "$demo_output/hashes.txt"
demo_start_api "$demo_output/requests.json"
for scene in before after; do
  label='BEFORE  /  Separate reports'
  color=33
  if [[ "$scene" == after ]]; then
    label='AFTER   /  Combined summary'
    color=32
  fi
  home="$demo_runtime/home-$scene"
  mkdir -p "$home"
  demo_capture_scene "$scene" 0 "$demo_runtime/$scene" "$demo_api_url/$scene" "$label" \
    "DEMO_SCENE=$scene" "DEMO_COLOR=$color" "HOME=$home" "XDG_CONFIG_HOME=$home/config" \
    OPENAI_CLI_NO_UPDATE_CHECK=1 OPENAI_ADMIN_KEY=synthetic-summary-admin OPENAI_ORG_ID=org_demo
done
demo_stop_api
shasum -a 256 -c "$demo_output/hashes.txt" > "$demo_output/verified.txt"
python3 -I - "$demo_output" <<'PY'
import json
import sys
from datetime import datetime, timezone
from pathlib import Path

out = Path(sys.argv[1])
log = json.loads((out / "requests.json").read_text())
start, end = (datetime.fromtimestamp(log[k], timezone.utc).date() for k in ("start", "end"))
period = f"{start} to {end}"
before, after = (" ".join((out / f"{scene}.txt").read_text().split()) for scene in ("before", "after"))
assert before == (
    "BEFORE / Separate reports Synthetic data / 7 UTC days "
    "$ openai admin usage report --since 7d --activity completions "
    f"Period: {period} UTC (end exclusive) Usage: completions "
    "PROJECT ID INPUT TOKENS OUTPUT TOKENS NUM MODEL REQUESTS "
    "proj_alpha 15000 2400 22 proj_beta 5000 600 8 "
    "$ openai costs report --since 7d "
    f"Period: {period} UTC (end exclusive) PROJECT CURRENCY AMOUNT "
    "proj_alpha usd 2.36 proj_beta usd 0.76 $"
), "Unexpected baseline transcript"
assert after == (
    "AFTER / Combined summary Synthetic data / 7 UTC days "
    "$ openai usage summary --since 7d Organization: org_demo Project: All projects "
    f"Period: {period} (UTC, end exclusive) Completions "
    "Requests: 30 Input tokens: 20000 Output tokens: 3000 "
    "Cost (all activity) usd 3.12 All pages fetched. $"
), "Unexpected summary transcript"
PY
demo_assemble_capture 500 before after
