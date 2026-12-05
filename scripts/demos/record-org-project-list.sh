#!/bin/bash
set -euo pipefail

if [ "$#" -ne 5 ]; then
  echo 'usage: record-org-project-list.sh BEFORE_BINARY AFTER_BINARY BASE_SHA CANDIDATE_SHA OUTPUT_DIR' >&2
  exit 2
fi
demo_source="$(cd "$(dirname "$0")" && pwd)"
source "$demo_source/capture_and_render.sh"
demo_prepare_capture "$demo_source/../.." "$1" "$2" "$3" "$4" "$5" "$demo_source/project-lifecycle/server.py"
demo_window_size="88x15"
demo_render_options=(--theme asciinema --font-family Menlo --font-size 20 --last-frame-duration 2)
demo_capture_metadata > "$demo_output/metadata.txt"
demo_start_api "$demo_output/requests.jsonl"
cat > "$demo_runtime/scene.sh" <<'SCENE'
set -uo pipefail
printf '\033[2J\033[H%s\n\n' "$DEMO_SCENE_LABEL"
printf '$ openai admin org projects list | cat\n\n'
openai admin org projects list | cat
status=$?
sleep 1.5
exit "$status"
SCENE
for scene in before after; do
  expected=0
  if [ "$scene" = before ]; then expected=3; fi
  mkdir -p "$demo_runtime/$scene-home"
  demo_capture_scene "$scene" "$expected" "$demo_runtime/$scene" "$demo_api_url" "$scene" \
    "HOME=$demo_runtime/$scene-home" OPENAI_ADMIN_KEY=synthetic-admin-key NO_COLOR=1
done
demo_stop_api
rg -q 'Unknown command' "$demo_output/before.txt"
rg -q 'Development' "$demo_output/after.txt"
test "$(wc -l < "$demo_output/requests.jsonl")" -eq 1
demo_assemble_capture 250 before after
