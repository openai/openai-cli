#!/bin/bash
set -euo pipefail
if [ "$#" -ne 5 ]; then
  echo 'usage: record.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA OUTPUT_DIR' >&2
  exit 2
fi
demo_source="$(cd "$(dirname "$0")" && pwd)"
demo_root="$(cd "$demo_source/../../.." && pwd)"
source "$demo_source/../capture_and_render.sh"
demo_prepare_capture "$demo_root" "$1" "$2" "$3" "$4" "$5" "$demo_source/server.py"
demo_start_api "$demo_output"
cp "$demo_source/scene.sh" "$demo_runtime/scene.sh"
demo_window_size=65x11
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
for scene in before after retry; do
  build=after
  status=0
  case "$scene" in
    before) build=before; label='Redirect the list to a file';;
    after) label='Save all matching completions';;
    retry) status=1; label='Try the same filename again';;
  esac
  home="$demo_runtime/$scene-home"
  mkdir "$home"
  demo_capture_scene "$scene" "$status" "$demo_runtime/$build" "$demo_api_url/$scene/v1" "$label" \
    "HOME=$home" "XDG_CONFIG_HOME=$home/config" OPENAI_CLI_NO_UPDATE_CHECK=1 NO_COLOR=1 \
    "DEMO_FILES=$demo_output/$build-files" "DEMO_STEP=$scene"
  if [ "$scene" = after ]; then
    cmp "$demo_output/before-files/completions.jsonl" "$demo_output/after-files/completions.jsonl"
  fi
done
demo_stop_api
shasum -a 256 -c "$demo_output/sources.sha256" > "$demo_output/validation.txt"
for build in before after; do
  cmp "$demo_output/expected.jsonl" "$demo_output/$build-files/completions.jsonl"
  test "$(ls -A "$demo_output/$build-files")" = completions.jsonl
done
for scene in before retry; do
  grep -Eq '^[[:space:]]*3 +completions\.jsonl$' "$demo_output/$scene.txt"
done
grep -Fxq 'Saved completions.jsonl' "$demo_output/after.txt"
grep -Fxq 'Stored completions: 3' "$demo_output/after.txt"
grep -Fxq 'All pages fetched.' "$demo_output/after.txt"
grep -Fxq 'The destination already exists. Choose a new --output path.' "$demo_output/retry.txt"
demo_assemble_capture 300 before after retry
printf 'Recorded stored Chat Completion export in %s\n' "$demo_output"
