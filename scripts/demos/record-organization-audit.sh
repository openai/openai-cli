#!/bin/bash
# Build both CLIs independently. See scripts/demos/README.md for replay tools.
# bash scripts/demos/record-organization-audit.sh BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA EMPTY_OUTPUT_DIR
set -euo pipefail
if [[ $# -ne 5 ]]; then
  echo "Usage: $0 BEFORE_BINARY AFTER_BINARY BEFORE_SHA AFTER_SHA EMPTY_OUTPUT_DIR" >&2
  exit 2
fi
here="$(cd "$(dirname "$0")" && pwd -P)"
source "$here/capture_and_render.sh"
demo_prepare_capture "$here/../.." "$@" "$here/organization_audit_fixture.py"
demo_window_size=92x33
demo_render_options=(--theme github-dark --font-family Menlo --font-size 20 --last-frame-duration 4)
{
  echo "Before $demo_before_sha"
  echo "After $demo_after_sha"
  echo "Synthetic organization audit on loopback, Bash PTY $demo_window_size"
  demo_capture_metadata
  shasum -a 256 "$0"
} > "$demo_output/metadata.txt"

cat > "$demo_runtime/scene.sh" <<'SCENE'
set -euo pipefail
args=(org audit --project-id proj_demo)
if [[ "$DEMO_SCENE_LABEL" == Before ]]; then
  args+=(--health)
else
  args+=(--empty-projects --review-permission files.write)
fi
printf '\033[2J\033[H\033[?25l\033[1;36m%s\033[0m    Synthetic project\n\n' "$DEMO_SCENE_LABEL"
printf '\033[36m$\033[0m openai %s\n\n' "${args[*]}"
sleep 0.7
openai "${args[@]}"
SCENE

demo_start_api "$demo_output/requests.log"
for scene in before after; do
  label=Before
  if [[ "$scene" == after ]]; then label=After; fi
  mkdir "$demo_runtime/$scene-home"
  demo_capture_scene "$scene" 0 "$demo_runtime/$scene" "$demo_api_url" "$label" \
    "HOME=$demo_runtime/$scene-home" OPENAI_ADMIN_KEY=synthetic-admin-key \
    OPENAI_CLI_NO_UPDATE_CHECK=1 OPENAI_CLI_NO_AUTO_UPDATE=1
done
demo_stop_api

for scene in before after; do
  grep -Fq 'Project proj_demo · Project access assignments: present' "$demo_output/$scene.txt"
  grep -Fq 'Project proj_demo · Project spend alerts: present' "$demo_output/$scene.txt"
done
grep -Fq 'Coverage: complete for requested checks' "$demo_output/after.txt"
grep -Fq 'No visible API keys, files or vector stores.' "$demo_output/after.txt"
grep -Fq 'user user_lee · role role_editor · files.write' "$demo_output/after.txt"
grep -Fq 'openai org access explain --project=proj_demo --user-id=user_lee' "$demo_output/after.txt"
grep -Fq 'openai inventory --only files,vector-stores --project-id=proj_demo' "$demo_output/after.txt"
test "$(grep -c '^/v1/files?' "$demo_output/requests.log")" -eq 1
test "$(grep -c '^/v1/vector_stores?' "$demo_output/requests.log")" -eq 1
if grep -Eq 'REJECTED|synthetic-(demo|admin)-key' "$demo_output/requests.log" "$demo_output/"*.cast; then
  echo 'Unexpected API request or credential in recording.' >&2
  exit 1
fi
demo_assemble_capture 700 before after
