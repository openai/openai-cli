#!/bin/bash
set -euo pipefail
if [[ $# -ne 5 ]]; then
  echo 'usage: record.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA OUTPUT_DIR' >&2
  exit 2
fi
here="$(cd "$(dirname "$0")" && pwd -P)"
source "$here/../capture_and_render.sh"
demo_prepare_capture "$here/../../.." "$1" "$2" "$3" "$4" "$5" "$here/fixture.py"
demo_start_api "$demo_output/requests.jsonl"
cp "$here/scene.sh" "$demo_runtime/scene.sh"
demo_window_size=75x17
demo_render_options=(--renderer resvg --font-family Menlo --font-size 18 --line-height 1.3
  --theme github-dark --fps-cap 20 --last-frame-duration 2)
{
  echo "Before commit: $demo_before_sha"
  echo "After commit: $demo_after_sha"
  echo "Window $demo_window_size, GitHub dark, Menlo 18 px, 1.3 line spacing"
  echo "Synthetic loopback API, isolated Bash PTYs, asciinema/agg replay"
  demo_capture_metadata
  shasum -a 256 "$here/scene.sh" "$here/record.sh" "$here/validate.py"
} > "$demo_output/metadata.txt"
for version in before after; do
  if [[ $version == before ]]; then
    expected=3
    label='Before'
  else
    expected=0
    label='After'
  fi
  mkdir -p "$demo_runtime/$version-home"
  demo_capture_scene "$version" "$expected" "$demo_runtime/$version" "$demo_api_url" "$label" \
    "HOME=$demo_runtime/$version-home" OPENAI_ADMIN_KEY=synthetic-admin-key \
    COLORTERM=truecolor 'COLORFGBG=15;0' OPENAI_CLI_NO_UPDATE_CHECK=1 OPENAI_CLI_NO_AUTO_UPDATE=1 \
    GOMAXPROCS=2 "EXPECTED=$expected"
  if [[ $version == before ]]; then test ! -s "$demo_output/requests.jsonl"; fi
done
demo_stop_api
demo_assemble_capture 270 before after
python3 "$here/validate.py" "$demo_output" | tee "$demo_output/validation.txt"
