#!/bin/bash
set -euo pipefail
test -t 0 && test -t 1 && test -t 2 || exit 99
cd "$DEMO_FILES"

# The heading and prompt belong to the recording. Leave CLI output untouched.
printf '\033[2J\033[H\n'
if [ "$DEMO_STEP" = before ]; then
  printf '\033[1;30;104m BEFORE \033[0m'
  operation=list
else
  printf '\033[1;30;102m AFTER  \033[0m'
  operation=export
fi
printf '  \033[1m%-40s\033[0m\033[38;2;164;187;212mSynthetic API\033[0m\n\n' "$DEMO_SCENE_LABEL"
command=(openai chat completions "$operation" --model model-demo)
options=(--limit 2)
redirect=''
if [ "$operation" = list ]; then
  options+=(--format jsonl --max-items -1)
  redirect=' > completions.jsonl'
else
  options+=(--output completions.jsonl)
fi
printf '\033[92m$\033[0m %s \\' "${command[*]}"
sleep 0.35
printf '\n    %s%s' "${options[*]}" "$redirect"
sleep 0.55
printf '\n'

status=0
if [ "$operation" = list ]; then
  "${command[@]}" "${options[@]}" > completions.jsonl
else
  "${command[@]}" "${options[@]}" || status=$?
fi
if [ "$DEMO_STEP" != after ]; then
  sleep 0.4
  printf '\033[92m$\033[0m wc -l completions.jsonl'
  sleep 0.25
  printf '\n'
  wc -l completions.jsonl
fi
printf '\n\033[92m$\033[0m '
sleep 0.3
exit "$status"
