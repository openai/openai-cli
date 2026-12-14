#!/bin/bash
set -euo pipefail
test -t 0 && test -t 1 && test -t 2 || exit 99
printf '\033[2J\033[H\033[?25l'
trap 'printf "\033[?25h"' EXIT

show_command() {
  printf '\033[1;36m$\033[0m \033[1m%s\033[0m\n' "$*"
  sleep 0.55
  "$@"
}

printf '\033[1;%sm%s\033[0m    \033[38;5;250mSynthetic data  /  7 UTC days\033[0m\n\n' "$DEMO_COLOR" "$DEMO_SCENE_LABEL"
sleep 0.35
if [[ "$DEMO_SCENE" == before ]]; then
  show_command openai admin usage report --since 7d --activity completions
  sleep 1.35
  printf '\n'
  show_command openai costs report --since 7d
else
  show_command openai usage summary --since 7d
fi
printf '\n\033[1;36m$\033[0m '
sleep 0.3
