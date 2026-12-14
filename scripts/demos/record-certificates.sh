#!/bin/bash
set -euo pipefail
if [ "$#" -ne 5 ]; then
  echo 'usage: record-certificates.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA OUTPUT_DIR' >&2
  exit 2
fi
demo_source="$(cd "$(dirname "$0")" && pwd)"
demo_root="$(cd "$demo_source/../.." && pwd)"
source "$demo_source/capture_and_render.sh"
demo_prepare_capture "$demo_root" "$1" "$2" "$3" "$4" "$5" \
  "${DEMO_API_BINARY:-$demo_root/dist/demos/bin/demo-api}"
demo_start_api
cat > "$demo_runtime/scene.sh" <<'SCENE'
set -euo pipefail
test -t 0 && test -t 1 && test -t 2 || exit 99
cd "$HOME"
printf 'synthetic' > demo.pem
printf '\033[2J\033[H\033[?25l\033[1;36m%s\033[0m    Synthetic certificate API\n\n' "$DEMO_SCENE_LABEL"
demo_run() {
  printf '\033[1;32m$\033[0m %s\n' "$*"
  sleep 0.5
  "$@"
  printf '\n'
}
demo_run openai admin certificates create --certificate @demo.pem --name Demo
sleep 0.8
demo_run openai admin projects certificates activate --project-id proj_demo --certificate-id cert_demo
sleep 3
SCENE
demo_window_size=98x15
demo_render_options=(--renderer resvg --font-family Menlo --font-size 18 --line-height 1.2 \
  --theme dracula --fps-cap 20 --last-frame-duration 3)
{
  echo "Before $demo_before_sha"
  echo "After $demo_after_sha"
  echo 'Local synthetic API, isolated Bash PTYs, 98x15, Menlo 18px, Dracula'
  demo_capture_metadata
  shasum -a 256 "$demo_source/record-certificates.sh" "$demo_source/main.go"
} > "$demo_output/metadata.txt"
for demo_scene in before after; do
  mkdir "$demo_runtime/$demo_scene-home"
  demo_capture_scene "$demo_scene" 0 "$demo_runtime/$demo_scene" "$demo_api_url" "$demo_scene" \
    "HOME=$demo_runtime/$demo_scene-home" OPENAI_ADMIN_KEY=synthetic-admin-key OPENAI_CLI_NO_UPDATE_CHECK=1 NO_COLOR=1
done
demo_stop_api
grep -Fxq 'Active: false' "$demo_output/before.txt"
grep -Fxq 'No results.' "$demo_output/before.txt"
grep -Fxq 'Certificate uploaded: cert_demo' "$demo_output/after.txt"
grep -Fxq 'Active for the organization: no' "$demo_output/after.txt"
grep -Fq 'could not confirm activation' "$demo_output/after.txt"
grep -Fxq 'Activation request for project proj_demo (cert_demo).' "$demo_output/after.txt"
grep -Fxq 'This command did not test mTLS enforcement.' "$demo_output/after.txt"
demo_assemble_capture 300 before after
