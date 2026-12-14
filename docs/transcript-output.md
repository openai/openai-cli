# Transcript timestamps

Finite transcription and translation responses show the complete transcript first.
Each segment then groups its text, speaker, timestamps, and details together.
Readable output applies in terminals and pipes.
For plain transcripts, use `gpt-transcribe`.
For translated text, use [Realtime file translation](audio-workbench.md#translate-a-recording-in-a-script).
Neither workflow returns word timings or speaker labels.

```sh
openai --format json audio transcribe --file meeting.wav --model gpt-transcribe > meeting.json
openai --transform text --raw-output audio transcribe --file meeting.wav --model gpt-transcribe --response-format json
openai audio translate --file meeting.wav --model gpt-realtime-translate --response-format text
```

## Preserve existing captions

OpenAI plans to retire Whisper and the previous transcription models on [February 26, 2027](https://developers.openai.com/api/docs/deprecations).
Before retirement, keep the source recording alongside its captions.

- Save existing timed or speaker-labeled responses with `--format json`.
- Save SRT or VTT responses with `--format raw` to preserve subtitle bytes and line endings.
- For new recordings, use a separate alignment or captioning tool if you need timed subtitles.
- For new speaker labels, use a separate speaker diarization step.

Caption arrival times do not represent word boundaries. Avoid using them as subtitle timestamps.

## Reading responses with segment metadata

The CLI groups the speaker and times under each segment.

```text
Thanks for calling. I need help.

Segments:
  1.
    Speaker: A
    Start: 00:00.000 (0 s)
    End: 00:05.200 (5.2 s)
    Text: Thanks for calling.

  2.
    Speaker: B
    Start: 00:05.200 (5.2 s)
    End: 00:12.800 (12.8 s)
    Text: I need help.
```

The API supplies the timestamps and speaker labels.
The CLI preserves segment order, including overlaps.
It rounds displayed timestamps to milliseconds and includes hours when needed.
Each timestamp includes its original numeric seconds, including sub-millisecond precision.
Segment IDs, confidence details, and unknown fields remain beside their segment's text and speaker.
Word timestamps, usage, and other response metadata remain below the transcript.
The API's field order determines each group's field order.

Missing speakers receive no invented label.
Missing, malformed, negative, reversed, or unusually represented timestamps retain their original values.
Malformed segment arrays retain the previous readable presentation.
Readable output escapes terminal controls without truncating long text.

The aggregate transcript remains available even when its words also appear in segments.
This repetition keeps the complete transcript readable while each segment retains its associated details.
Segment text preserves its original spaces, tabs, and newlines.

JSON, JSONL, YAML, pretty, explore, raw output, and extraction keep their existing behavior.
Plain text, SRT, VTT, and streaming retain the [existing audio presentation](readable-audio.md).
These transcript formatting rules do not change model defaults, request inputs, or streaming behavior.
