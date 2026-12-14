set -euo pipefail
test -t 0 && test -t 1
printf '\033[2J\033[H\033[1;38;2;138;168;255m%s\033[0m  \033[38;2;164;172;194m%s\033[0m\n\n' "$DEMO_SCENE_LABEL" 'Project service tiers  /  synthetic data'
printf '%s\n' '$ openai projects service-tier-settings update \' '    --project-id proj_demo --default fast --enabled-tiers fast,flex'
sleep .65
code=0
openai projects service-tier-settings update \
    --project-id proj_demo --default fast --enabled-tiers fast,flex || code=$?
test "$code" -eq "$EXPECTED"
sleep 1
printf '\n%s\n' '$ openai projects service-tier-settings retrieve --project-id proj_demo'
sleep .65
code=0
openai projects service-tier-settings retrieve --project-id proj_demo || code=$?
test "$code" -eq "$EXPECTED"
sleep .35
exit "$code"
