# Reading audio results

Transcription and translation results print the transcript first. Metadata,
including language, duration, timestamps, speaker segments, log probabilities,
usage and unfamiliar fields, remains below it. Readable output applies in pipes
as well as terminals.

```sh
openai audio:transcriptions create --file sample.wav --model gpt-transcribe
openai audio:transcriptions create --file sample.wav --model gpt-transcribe --stream=true
openai --format json audio:transcriptions create --file sample.wav --model gpt-transcribe
```

For transcript-only output, extract text from the JSON response.
The file then contains the transcript without response metadata.

```sh
openai --transform text --raw-output audio transcribe --file sample.wav --model gpt-transcribe --response-format json > transcript.txt
```

For multilingual audio, repeat `--languages` to supply language hints to `gpt-transcribe`.
For example, `--languages en --languages es` sends two entries in `languages[]`.
Models that accept a single input language use `--language`, which sends the separate `language` field.

## Translate a recording

Use [Realtime translation](audio-workbench.md#translate-a-recording-in-a-script) with FFmpeg and a named recording.
The CLI waits for the last translated caption before writing the result.
A failed session exits unsuccessfully and leaves stdout empty.

```sh
openai audio translate --file sample.wav --model gpt-realtime-translate
openai --format json audio translate --file sample.wav --model gpt-realtime-translate --target-language fr
```

The default target language is English. The JSON result contains a single `text` field.
Realtime translation provides no timestamps or subtitle files.

## Timestamps and subtitles

Keep the recordings, timed JSON and subtitle files from existing workflows.
[Preserve existing captions](transcript-output.md#preserve-existing-captions) before the February 26, 2027 shutdown.
For scripts that pipe audio, [stage the recording before translation](audio-workbench.md#translate-audio-from-stdin).

## Streamed transcripts and text output

Streamed transcript deltas appear immediately. A matching final text snapshot
does not repeat the transcript. Revised final text is labeled as an update.
Diarized events retain segment IDs, speakers and timestamps; a final aggregate
may repeat the segment text because it is a separate representation.

The existing `--response-format text`, `srt` and `vtt` responses keep their text
instead of being interpreted as JSON. Readable output escapes terminal controls
and adds a final newline when needed. Use `--format raw` to retain the exact
subtitle bytes, including CRLF line endings. JSON formats encode native text as
a JSON string.

## Speech output

Use [Realtime speech](audio-workbench.md) for new WAV or PCM recordings.

```sh
openai audio speak --model gpt-realtime-2.1-mini --voice coral --input 'Hello' --response-format wav --output speech.wav
```

The [speech guide](https://developers.openai.com/api/docs/guides/text-to-speech) lists January 6, 2027 as the shutdown date for the legacy speech models.
For MP3, [convert the completed WAV recording locally](audio-workbench.md).

## Existing Speech API streams
Speech SSE shows an audio-size summary and retains usage and other metadata.
No audio is played automatically. Explicit JSON, JSONL, YAML, pretty and explore
formats retain event payloads; `--transform` retains extraction behavior.
`--format raw`, `--raw-output` without extraction, and `--output` retain the
original SSE bytes. Binary speech and other downloads keep their existing
stdout and file behavior regardless of the presentation format.

Failures and interrupted streams retain already written output and exit
unsuccessfully. A stream that starts recognized audio events but ends before
its final event is incomplete. Unknown events remain visible. Raw speech SSE
is checked for failures while its bytes are copied; a saved partial file is
not reported as a successful download.

Model and response format support depend on the API.
