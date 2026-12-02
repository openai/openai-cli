# Project rate-limit commands

The recording compares the direct list command on two builds using the same synthetic project records.
Each build lists an empty project and then displays a model's limits with `--format text`.
The current command and its original spelling share the same generated API action.

## Synthetic recording

Build the baseline and candidate into separate local executables.
Use the shared asciinema/agg capture tools and keep media outside Git:

```sh
PATH="$HOME/.cache/cli-terminal-replay/bin:$PATH" \
  scripts/demos/project-rate-limits/record.sh \
  /tmp/f32-before/openai /tmp/f32-after/openai \
  BASE_SHA CANDIDATE_SHA /tmp/f32-demo
```

The recorder starts a loopback-only synthetic API and checks process statuses and visible results.
It uses temporary homes and a fake key. It stops its own server and removes temporary state.
`DEMO_SIZE=40x36` records narrow output. `DEMO_THEME=solarized-light` selects a light replay theme.
These recordings do not establish live API acceptance or native graphical-terminal behavior.
