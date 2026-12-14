#!/bin/bash
set -euo pipefail
if [ "$#" -ne 5 ] && ! { [ "$#" -eq 6 ] && [ "$6" = --filters ]; }; then
  echo 'usage: record.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA OUTPUT_DIR [--filters]' >&2
  exit 2
fi
demo_source="$(cd "$(dirname "$0")" && pwd)"
demo_root="$(cd "$demo_source/../../.." && pwd)"
source "$demo_source/../capture_and_render.sh"
demo_prepare_capture "$demo_root" "$1" "$2" "$3" "$4" "$5" "$demo_source/server.py"
mode=${6:-}
demo_start_api "$demo_output" "$mode"
cp "$demo_source/scene.sh" "$demo_runtime/scene.sh"
demo_window_size=65x11
steps=(before after retry)
before_file=completions.jsonl
after_file=completions.jsonl
if [ "$mode" = --filters ]; then
  steps=(before after without)
  demo_window_size=65x14
  before_file=all.jsonl
  after_file=matches.jsonl
fi
demo_render_options=(--renderer resvg --font-family Menlo --font-size 26 --line-height 1.3 \
  --theme github-dark --fps-cap 20 --last-frame-duration 3)
{
  echo "Before commit: $demo_before_sha"
  echo "After commit: $demo_after_sha"
  echo "Bash PTY replay, synthetic loopback API, $demo_window_size, Menlo 26px, github-dark"
  demo_capture_metadata
  python3 --version
} > "$demo_output/metadata.txt"
shasum -a 256 "$demo_before" "$demo_after" "$demo_source"/{server.py,record.sh,scene.sh} \
  "$demo_source/../capture_and_render.sh" > "$demo_output/sources.sha256"

mkdir "$demo_output/before-files" "$demo_output/after-files"
for scene in "${steps[@]}"; do
  build=after
  files=after-files
  file=$after_file
  status=0
  case "$scene" in
    before) build=before; files=before-files; file=$before_file; label='Redirect the list to a file';;
    after) label='Save all matching completions';;
    retry) status=1; label='Try the same filename again';;
    without) files=without-files; mkdir "$demo_output/$files"; file=replies.jsonl; label='Save replies without tool calls';;
  esac
  if [ "$mode" = --filters ]; then
    case "$scene" in
      before) label='Export every record for this model';;
      after) label='Find the order on page two';;
    esac
  fi
  home="$demo_runtime/$scene-home"
  mkdir "$home"
  demo_capture_scene "$scene" "$status" "$demo_runtime/$build" "$demo_api_url/$scene/v1" "$label" \
    "HOME=$home" "XDG_CONFIG_HOME=$home/config" OPENAI_CLI_NO_UPDATE_CHECK=1 NO_COLOR=1 \
    "DEMO_FILES=$demo_output/$files" "DEMO_STEP=$scene" "DEMO_MODE=$mode" "DEMO_FILE=$file"
  if [ "$scene" = after ] && [ "$mode" != --filters ]; then
    cmp "$demo_output/before-files/completions.jsonl" "$demo_output/after-files/completions.jsonl"
  fi
done
demo_stop_api
shasum -a 256 -c "$demo_output/sources.sha256" > "$demo_output/validation.txt"
cmp "$demo_output/expected.jsonl" "$demo_output/before-files/$before_file"
expected=expected.jsonl
if [ "$mode" = --filters ]; then
  expected=matching.jsonl
  cmp "$demo_output/without.jsonl" "$demo_output/without-files/replies.jsonl"
  test "$(ls -A "$demo_output/without-files")" = replies.jsonl
fi
cmp "$demo_output/$expected" "$demo_output/after-files/$after_file"
test "$(ls -A "$demo_output/before-files")" = "$before_file"
test "$(ls -A "$demo_output/after-files")" = "$after_file"
python3 -I -B - "$demo_output" "$mode" <<'PY'
from pathlib import Path
import sys

count = ["$ wc -l completions.jsonl", "3 completions.jsonl"]
expected = {
    "before": count,
    "after": ["Saved completions.jsonl", "Stored completions: 3", "All pages fetched."],
    "retry": ["The destination already exists. Choose a new --output path.", *count],
}
if sys.argv[2] == "--filters":
    expected = {
        "before": ["Saved all.jsonl", "Stored completions: 3", "All pages fetched."],
        "after": ["Saved matches.jsonl", "Stored completions: 1", "All pages fetched."],
        "without": ["Saved replies.jsonl", "Stored completions: 2", "All pages fetched."],
    }
for scene, result in expected.items():
    lines = (Path(sys.argv[1]) / f"{scene}.txt").read_text().splitlines()
    # Skip the heading and command. Check all output up to the final prompt.
    visible = [line.strip() for line in lines if line.strip()]
    start = 6 if sys.argv[2] == "--filters" and scene == "after" else 3
    if visible[start:] != [*result, "$"]:
        raise SystemExit(f"Unexpected {scene} transcript. Check {scene}.txt.")
PY
demo_assemble_capture 300 "${steps[@]}"
printf 'Recorded stored Chat Completion export in %s\n' "$demo_output"
