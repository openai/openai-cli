# Project service tier demo

This demo runs the same update and read commands in two isolated Bash terminals.
The earlier CLI rejects both commands. The candidate changes the default tier and reads back the settings.

The fixture uses synthetic credentials and a loopback server. It stores changes in memory.
The replay does not verify live API eligibility or graphical terminal support.

Use Bash, Python 3, Menlo, asciinema, agg, ffmpeg and ffprobe.
Set `BEFORE` to the earlier CLI executable, such as v1.63.1.
Set `AFTER` to the candidate executable.
Supply both full commit hashes. Choose a new output directory outside the repository.

Run the recorder from the repository root.

```sh
bash scripts/demos/project-service-tiers/record.sh \
  "$BEFORE" "$AFTER" "$BEFORE_SHA" "$AFTER_SHA" /tmp/project-service-tiers-demo
```

The recorder verifies both exit statuses, the update body, the read and the displayed settings.
It saves the GIF, screenshots, transcripts and verification results in the output directory.
