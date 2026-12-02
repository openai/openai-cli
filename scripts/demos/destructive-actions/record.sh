#!/bin/bash
# Usage: bash record.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA EMPTY_OUTPUT_DIR
set -euo pipefail
umask 077
scene_dir="$(cd "$(dirname "$0")" && pwd -P)"
root="$(cd "$scene_dir/../../.." && pwd -P)"
source "$root/scripts/demos/capture_and_render.sh"
demo_prepare_capture "$root" "$@" "$scene_dir/fixture.py"
demo_start_api "$demo_output/requests.txt"
{
  echo "Before $demo_before_sha"
  echo "After $demo_after_sha"
  echo 'macOS terminal replay with a synthetic skill on loopback.'
  demo_capture_metadata
} > "$demo_output/metadata.txt"
demo_window_size=60x9
palette='141923,edf0f6,202734,ff6b81,83cfab,e8c477,8aa8ff,c6a9eb,8ed7da,edf0f6,374254,ff9aa8,a2dfbe,f0d5a7,a9beff,d8c0f0,b1e8e8,ffffff'
demo_render_options=(--font-family Menlo --font-size 22 --line-height 1.2 --theme "$palette" --fps-cap 15 --last-frame-duration 2.5)
cat > "$demo_runtime/scene.sh" <<'SCENE'
set -eu
printf '\033[2J\033[H\033[48;2;32;39;52m  %-55s  \033[0m\n\n' "$DEMO_SCENE_LABEL"
printf '\033[38;2;138;168;255m$\033[0m openai skills delete skill_demo\n'
sleep 0.4
if [ "$DEMO_ACTION" = before ]; then
  exec openai skills delete skill_demo
fi
exec expect <<'EXPECT'
set timeout 8
spawn -noecho openai skills delete skill_demo
expect {
    -exact {[y/N]} {}
    timeout {exit 1}
    eof {exit 1}
}
after 1000
if {$env(DEMO_ACTION) eq "confirm"} { send -- "y" }
send -- "\r"
expect {
    eof {}
    timeout {exit 1}
}
set status [wait]
exit [expr {[lindex $status 2] == 0 ? [lindex $status 3] : 1}]
EXPECT
SCENE

for action in before enter confirm; do
  case "$action" in
    before) build=before; label='Before · Delete ran immediately'; count=1; outcome='Deleted: true' ;;
    enter) build=after; label='After · Press Enter'; count=1; outcome='Canceled. Nothing was deleted.' ;;
    confirm) build=after; label='After · Type y, then press Enter'; count=2; outcome='Deleted skill skill_demo.' ;;
  esac
  mkdir "$demo_runtime/home-$action"
  demo_capture_scene "$action" 0 "$demo_runtime/$build" "$demo_api_url" "$label" \
    HOME="$demo_runtime/home-$action" XDG_CONFIG_HOME="$demo_runtime/home-$action" \
    OPENAI_CLI_NO_AUTO_UPDATE=1 OPENAI_CLI_NO_UPDATE_CHECK=1 COLORTERM=truecolor COLORFGBG='15;0' DEMO_ACTION="$action"
  grep -Fq "$outcome" "$demo_output/$action.txt"
  test "$(wc -l < "$demo_output/requests.txt")" -eq "$count"
  test "$(grep -Fxc /v1/skills/skill_demo "$demo_output/requests.txt")" -eq "$count"
done
demo_stop_api
demo_assemble_capture 250 before enter confirm
