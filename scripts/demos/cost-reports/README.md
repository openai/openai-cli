# Project cost report demo

## Report by line item

Start the local fixture in Bash. It serves two pages and uses a synthetic Admin key.

```sh
fixture_dir=$(mktemp -d)
python3 scripts/demos/cost-reports/server.py "$fixture_dir/address" \
  "$fixture_dir/requests.jsonl" "$fixture_dir/fixture.json" line-item &
fixture_pid=$!
while [ ! -s "$fixture_dir/address" ] && kill -0 "$fixture_pid" 2>/dev/null; do sleep 0.1; done
```

Run the same report with each build. Version 1.61.0 rejects the grouping.
The new CLI totals USD 12.34 for input tokens and USD 4.56 for output tokens.

```sh
OPENAI_ADMIN_KEY=synthetic-cost-report-demo-admin \
  openai --base-url "$(cat "$fixture_dir/address")/after" costs report \
  --from 2026-10-01 --to 2026-10-08 --group-by line-item
```

Stop the fixture when finished.

```sh
kill "$fixture_pid"
wait "$fixture_pid"
```

## Report by project

Run the same command before and after this change. The baseline exits with an unknown command or option.
The candidate totals two synthetic pages for October 1 through October 7 UTC:

```text
proj_alpha  usd  12.34
proj_beta   usd  4.56
```

Use macOS with Bash, Python 3, asciinema 3, agg, ffmpeg, ffprobe, and the Menlo font.
Place these tools on your PATH. Run from the candidate checkout.
Set `BASE_REF` to the comparison commit on main. Both builds and all recordings stay outside the repository.

```sh
BASE_REF=origin/main
baseline=$(git rev-parse "$BASE_REF")
candidate=$(git rev-parse HEAD)
artifacts=$(mktemp -d)
mkdir "$artifacts/baseline"
git archive "$baseline" | tar -xf - -C "$artifacts/baseline"
(cd "$artifacts/baseline" && go build -o "$artifacts/before-openai" ./cmd/openai)
go build -o "$artifacts/after-openai" ./cmd/openai
bash scripts/demos/cost-reports/record.sh \
  "$artifacts/before-openai" "$artifacts/after-openai" \
  "$baseline" "$candidate" "$artifacts/media"
```

Record from a clean candidate checkout, or set `DEMO_AFTER_SOURCE_STATE` to describe local changes.
The recorder uses isolated Bash terminals, fake credentials, and a loopback Costs API.
It checks exit codes, pagination, request parameters, and totals.

Inspect `before.png`, `after.png`, and `comparison.gif` in the media directory.
The images show actual CLI output rendered from recorded terminals. They use 80 columns, 15 rows, and Menlo at 18 pixels.
The directory also contains both terminal recordings, transcripts, file hashes, and request logs.

For a lossless two-frame GIF of the screenshots, use Python with Pillow:

```sh
python3 scripts/demos/cost-reports/assemble_snapshot_gif.py \
  "$artifacts/media/before.png" "$artifacts/media/after.png" \
  "$artifacts/media/comparison-snapshots.gif"
```
