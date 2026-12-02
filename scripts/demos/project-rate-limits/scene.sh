#!/bin/bash
set -euo pipefail
test -t 0 && test -t 1 && test -t 2 || exit 99
printf '\033[2J\033[H%s\n' "$DEMO_SCENE_LABEL"
printf '%s\n\n' 'Synthetic local API | project rate limits'
verb=list
if [ "$DEMO_SCENE" = before ]; then
  verb=list-rate-limits
fi
for project in proj_empty proj_demo; do
  printf '$ openai projects rate-limits %s %s --format text\n' "$verb" "$project"
  openai projects rate-limits "$verb" "$project" --format text
  printf '\n'
done
sleep 2
