#!/bin/bash
set -euo pipefail
if [ "$#" -ne 5 ]; then
  echo 'usage: record.sh BEFORE AFTER BEFORE_SHA AFTER_SHA OUTPUT_DIR' >&2
  exit 2
fi
root="$(cd "$(dirname "$0")/../../.." && pwd -P)"
source "$root/scripts/demos/capture_and_render.sh"
# These scenes fail locally, so they require no API helper.
demo_prepare_capture "$root" "$1" "$2" "$3" "$4" "$5" /usr/bin/true
demo_window_size=96x32
demo_render_options=(--font-family Menlo --font-size 18 --theme dracula --line-height 1.2 --last-frame-duration 2)
cat > "$demo_runtime/scene.sh" <<'SCENE'
#!/bin/bash
set -u
: > "$DEMO_STATUS_FILE" || exit 1
printf '%s\n\n' "$DEMO_SCENE_LABEL"
cd "$DEMO_ISOLATED_HOME"
run_case() {
  case_name="$1"
  expected="$2"
  shift 2
  printf '$ openai %s\n' "$*"
  openai "$@"
  actual=$?
  printf '%s\t%s\n' "$case_name" "$actual" >> "$DEMO_STATUS_FILE" || exit 1
  test "$actual" -eq "$expected" || exit 1
  printf '\n'
}
run_case command-typo 3 model list
run_case unknown-command 3 models xyz
run_case login 3 auth login
run_case help-typo 3 help audio transcriptons create
run_case option-typo 1 models list --max-itmes 2
run_case missing-upload 1 files upload missing.txt --purpose user_data
run_case missing-part 1 uploads parts create --upload-id upload_demo --data missing.bin
sleep 1
SCENE
mkdir -p "$demo_runtime/home"
demo_capture_metadata > "$demo_output/metadata.txt"
printf 'Before source: %s\nAfter source: %s\nTerminal replay; synthetic local input failures; no API requests.\n' "$3" "$4" >> "$demo_output/metadata.txt"
printf 'command-typo\t3\nunknown-command\t3\nlogin\t3\nhelp-typo\t3\noption-typo\t1\nmissing-upload\t1\nmissing-part\t1\n' > "$demo_runtime/expected-statuses.tsv"
for phase in before after; do
  demo_capture_scene "$phase" 0 "$demo_runtime/$phase" http://127.0.0.1:1 \
    "$phase: actionable errors (terminal replay)" \
    HOME="$demo_runtime/home" DEMO_ISOLATED_HOME="$demo_runtime/home" COLORFGBG='15;0' COLORTERM=truecolor GOMAXPROCS=2 \
    DEMO_STATUS_FILE="$demo_output/$phase-statuses.tsv"
  cmp "$demo_runtime/expected-statuses.tsv" "$demo_output/$phase-statuses.tsv"
  if grep -qF '[exit' "$demo_output/$phase.txt"; then exit 1; fi
  if grep -E 'synthetic-private-|authorization|Traceback|panic:' "$demo_output/$phase.txt"; then
    exit 1
  fi
done
grep -F 'Unknown help topic.' "$demo_output/before.txt"
# Each invocation must emit exactly its expected one-line diagnostic.
awk 'found { print; found=0; next } /^\$ openai / { found=1; next } NF && !/^after:/ { exit 1 }' \
  "$demo_output/after.txt" > "$demo_runtime/diagnostics.txt"
cat > "$demo_runtime/expected-diagnostics.txt" <<'EXPECTED'
Unknown command. Try 'models list'.
Unknown command. Run 'openai help models' to see available commands.
This CLI uses an API key. Run 'openai help setup' for setup instructions.
Unknown help topic. Try 'openai help audio transcriptions create'.
Unknown option. Try --max-items instead.
File not found. Check the path for --file.
File not found. Check the path for --data.
EXPECTED
diff -u "$demo_runtime/expected-diagnostics.txt" "$demo_runtime/diagnostics.txt"
demo_assemble_capture 250 before after
