# Speech controls and retained audio

Run this command with terminal input and output:

```sh
openai audio speak
```

Type in the editor below **Text to speech**. The caret marks the insertion point as text wraps.
Instructions and Voice stay on the form. Settings summarizes the model, format, and speed.
Select Settings and press Enter to review the model or edit format and speed. Escape collapses Settings and keeps applied values.
Model and format pickers show the applied value under Current. Arrow keys browse choices. Enter applies the highlighted choice.
Wide terminals show descriptions beside each choice. Smaller terminals show the highlighted choice's description below the list.
Each new form fills Instructions with the editable example: “Speak warmly and clearly.”
The form sends this example unless you edit or clear it.
Clear form empties both editors. It does not restore the example.

Tab moves through Text, Instructions, Settings, then Audio. Wide terminals include Actions between Settings and Audio.
Shift+Tab reverses that order.
Up and Down move between sections at their boundaries.
Inside an editor, arrows move through multiline and wrapped text before leaving the first or last visual row.
In wide layouts, Right at the end of the draft selects Delivery's Settings row.
Left from Settings returns to the script at the same caret position.
Modified arrows and active selections remain inside the editor.
Up from Voice returns to Instructions when the model supports them.
Down from the bottom row of the stacked form moves to Audio. It focuses the waveform when the recording has one.
When Generate speech, History, and More actions share a row, Left and Right move between them.
From a setting, Home selects Voice and End moves to the final action.
Enter opens a choice or starts generation from an editor.
Enter on Speed accepts a number from 0.25 to 1.5 for Realtime speech. Left and Right adjust speed by 0.25.
Alt+Enter adds a newline. Ctrl+G generates from any ordinary form section.
Ctrl+S opens Save for the current recording. Before generation, it shows “Generate speech first.”
Ctrl+O focuses Audio without starting playback.
Navigation preserves draft text and playback. Navigation never generates speech.

When you reopen a Speech API recording, the form prepares a Realtime draft.
The draft keeps your text, instructions, and compatible settings.
It replaces unsupported voices with Coral and unsupported formats with WAV.
It resets missing speeds and speeds outside 0.25 to 1.5 to 1.
Review those settings before generating new speech.
Playback, inspection, and export still use the original recording and metadata.

Generate speech is the primary action. At 110 columns and 24 rows, Actions shares its row.
Press Right from Generate speech or the Settings heading to enter Actions. Tab from Settings also enters Actions.
Left and Right move between actions. Enter opens the selected action. Home selects Generate. End selects the last action.
In Voice studio, Up from the first script line selects Generate speech. Down from Generate returns to Script.
Down from a secondary action enters Audio. Up from the waveform returns to the action you left.
Actions contains History, Preview voice, Clear form, View command, and Help.
On smaller terminals, select More actions and press Enter.
View command shows the Bash/zsh invocation first. The JSON request follows, with one field per line.
Up/Down and PageUp/PageDown scroll it. Home/End select its start or end.
Escape returns to More actions with View command selected.
Tab focuses Audio. Shift+Tab returns to the More actions control.
Press `c` in View command to copy the complete Bash/zsh command and stay in the form.
Copy uses the shell text, including line continuations. It excludes the title, colors, and display wrapping.
Local macOS sessions use the system pasteboard. Other sessions request clipboard access from the terminal.
Some terminals decline that request. Use Ctrl+P to print the command in those sessions.
Ctrl+P prints the same command to the terminal and exits. Neither action generates speech.
A prior failed action keeps its error and unsuccessful exit status, even when printing succeeds.
Cancellation or cleanup failures detected before printing prevent output. Later output or closure failures still exit unsuccessfully.
The command preserves supported project, organization, and endpoint overrides.
Private credential overrides suppress the command instead of exposing their values.
The editors normalize line endings, expand tabs, and remove unsupported control and replacement characters.
Use direct flags or file inputs to preserve text that the editors normalize.
Existing `@file` expansion and escaped `\@` literal input rules still apply to direct commands.

Choosing a model or voice does not generate speech.
Preview voice explicitly generates and plays a short sample using the selected settings.
An identical retained sample can play again without another API request.
With the audition result focused, Esc restores a previous result if one exists, then returns to Text.
Normal generation also requires an explicit action.
Press Esc during generation to stop it and return to the script. The draft and previous recording remain available.

The form retains completed audio, request inputs, and settings in private local History.
It stores History under the operating system's user cache directory, within `openai/audio`.
History can contain sensitive text.
Clear form resets the draft and current result. It preserves History and exported files.
In History, Ctrl+P toggles autoplay when you open a recording. Autoplay starts off and the CLI remembers your choice.
Press Ctrl+D in History to open the Clear History confirmation. Press Y to clear cached recordings and voice previews.
Clear History keeps the current draft and exported files.

The form shows local validation beside the field that needs attention.
If generation fails with a previous recording available, the player keeps that recording and shows the cause.
Press F1 for recovery details. Press Ctrl+G to retry when ready.
A generation failure without a previous recording opens Error details directly.
Multiple instructions appear in order. A missing API key shows one setup command using the same CLI invocation.
For an installed CLI, the command is `openai help setup`.
When you launch with `go run ./cmd/openai`, the command is `go run ./cmd/openai help setup`.
Up and Down scroll long messages. Escape restores the interrupted form or dialog.
More actions includes Last error while that failure remains current. F1 also reopens Error details.
Viewing or dismissing an error never retries the request. The command retains its original exit status.

Completed results show their format and byte count.
When analysis succeeds, they also show a waveform derived from decoded samples and duration.
Result labels retain the original generation settings when you change the form.
Left and Right select Play, Save, or the playback clock. The clock becomes selectable when the duration is known.
Select the clock and press Enter to set the playback time.
Up focuses the waveform. Down returns to the selected action.
On the waveform, Left and Right move the playback position. Shift moves five waveform bars.
With a measured recording focused, press G to enter a time. Typing a digit also starts time entry.
Enter seconds such as `2.5` or a timestamp such as `1:02.500`. Enter applies the time. Esc cancels.
Invalid input restores the current position in the field. You can type a replacement immediately.
Playback continues while you edit. Selecting a different position stops playback.
Space plays from the selected position. Once the player reports progress in a measured recording, Space pauses.
Resume starts playback from the last reported position. Otherwise the control shows Stop.
The marker follows player-reported progress. Players without progress reports keep a stationary marker.
With the result focused, S opens Save and H opens History.
Save exports the complete original audio, including when playback starts from a selected position.
The default destination is `~/Downloads/gpt-audio`, with a filename derived from the retained prompt.
Save opens with the Save to field focused. Edit the folder or keep the suggested destination.
Press Enter to focus Save audio. Press Enter again to write the file.
Tab moves between Filename, Save to, and Save audio. Default-name collisions receive numbered filenames.
History is available directly in the form and through More actions.
History shows prompt previews and generation metadata. Opening an entry restores its settings without generation.

Native WAV analysis supports PCM at 8, 16, 24, or 32 bits and floating-point samples at 32 or 64 bits.
API PCM also supports waveform analysis without external tools.
MP3, Opus, AAC, FLAC, and other WAV variants require FFmpeg on `PATH`.
Those WAV variants include compressed encodings, RF64, and streaming headers with unknown lengths.
Playback requires FFplay. Audio requiring external decoding also needs FFmpeg.
The CLI does not install either tool.
Missing tools do not delete retained audio or prevent exporting its original bytes.
Replay starts a completed recording from the beginning.

New forms use `gpt-realtime-2.1-mini`, the Coral voice, and WAV output.
The CLI sends a text script and delivery instructions through the Realtime API when you generate speech.
You can choose WAV or raw signed 16-bit, 24 kHz mono PCM.
OpenAI recommends this model for the speech migration. [Text-to-speech guide](https://developers.openai.com/api/docs/guides/text-to-speech)

OpenAI plans to retire the previous Speech API models on [January 6, 2027](https://developers.openai.com/api/docs/deprecations).
Use the Realtime model in scripts. The CLI opens a Realtime session for this model.
Explicit model IDs still reach their original endpoints. The CLI never substitutes a different model in a direct request.

Use a filename to save the recording. Use `--output -` to write the same audio bytes to stdout.

```sh
openai audio speak --model gpt-realtime-2.1-mini --voice coral --input 'Hello.' --instructions 'Speak warmly.' --response-format wav --speed 1 --output hello.wav

# Send WAV bytes to stdout.
openai audio speak --model gpt-realtime-2.1-mini --voice coral --input 'Hello.' --response-format wav --output - > greeting.wav

# Convert the completed recording locally if your player requires MP3.
ffmpeg -i hello.wav hello.mp3
```

Direct commands skip the form and private History.
Realtime speech returns a recording. Scripts that process Speech API server-sent events must change how they consume audio.

Local result commands use IDs from history:

```sh
openai audio history
openai --format json audio history
openai audio inspect AUDIO_ID
openai audio play AUDIO_ID
openai audio export AUDIO_ID --output saved.wav
openai audio export AUDIO_ID --output - > saved.wav

# Delete owned local history, including retained auditions.
# Previously exported files remain unchanged.
openai audio history --clear

# Print the embedded audio editor dependency notice.
openai audio licenses
```

These local commands need no API key and send no API request.
The export command preserves the original response bytes, regardless of the destination extension.
Inspect supports existing machine formats and extraction; JSON includes measured peaks and duration.
History lists ordinary results and hides cached auditions.
Damaged history records produce an error while valid records remain available.

Ctrl+C cancels pending work. The CLI closes owned media helpers before exiting.
If terminal output remains blocked, cancellation still restores native terminal modes without waiting indefinitely.
The blocked output can prevent cursor, bracketed-paste, and screen cleanup sequences from reaching the terminal.
Failed analysis or playback never triggers another generation request.
The CLI retains completed audio when optional analysis fails.

The [speech API reference](https://developers.openai.com/api/reference/resources/audio/subresources/speech/methods/create) defines request controls.
The [text-to-speech guide](https://developers.openai.com/api/docs/guides/text-to-speech) documents formats and model-specific voices.
See [transcript output](transcript-output.md) for finite transcription and translation presentation.

## Translate in the terminal

```sh
openai audio translate-live
```

The terminal starts on **Start microphone**. **Output** shows the system playback device when available.
Press P to play a local test tone. Press Enter to start capture.
Speak when the terminal shows **Listening**.
Press M to release the microphone while translated audio continues playing. Press M again to resume capture.
Press Space once to stop capture. The CLI waits for final captions and finishes playing any remaining speech.
While **Finishing translation…** appears, press S to queue a save or Space to queue replay when audio is available.

Use Left or Right to choose **Audio file** or **Typed text**.
Press Enter to edit the input. In the file field, press Tab to complete a path.
Press Enter to apply the input. Press Enter on **Translate file** or **Translate text** to submit it.
Typed text uses the Responses API. The CLI sends the text literally, including a leading `@`.

Choose **To** to change the target language.
Press Ctrl+S to change the models, playback, noise reduction, or save folder.
Press `?` to see more shortcuts. Use F1 while editing.
The CLI estimates the original language from captions. It shows a hint when the language matches your target.

If a request fails before producing output, the form selects **Retry translation**.
Press Enter to retry with the same input. You can save any captions or audio from an interrupted session.

Audio input requires FFmpeg. Audio playback requires FFplay. Use `--no-playback` for captions without speaker output.
On macOS, allow microphone access for your terminal when the system prompts you.
On Windows, supply the DirectShow microphone name with `--input-device`. Linux uses PulseAudio.

```sh
openai audio translate-live --target-language es
openai audio translate-live --file recording.wav --target-language fr
openai audio translate-live --timing
```

With `--timing`, the CLI prints capture, caption, and playback times when you exit `audio translate-live`.
The player clock measures playback progress. It cannot confirm that you heard the audio.

### Replay and save a translation

Press Space on the result to play, pause, or resume translated audio.
Use Left or Right to seek while paused. Press T to read the full transcript.
Press Tab to switch between original and translated captions.

Press S to save the result to Translation History.
The CLI creates a private directory for the captions and any translated WAV audio.
Use `--output-dir` to choose the parent folder.
If you stop a file before it finishes, Translation History marks the saved result **Partial**.
For microphone recordings, the CLI shortens trailing silence of at least one second to 250 ms.
It preserves pauses between phrases.

Press H after saving to open Translation History with that result selected.
You can also choose **Translation history** from setup to browse the current save folder.
Press Enter to open a result. Press P to replay its audio.
Voice Studio keeps speech History separately.
On the result screen, press Esc to return to setup or Q to exit. Save first to keep the result.

### Share browser-tab audio

```sh
openai audio translate --live
```

This mode opens a private local browser page. It keeps your API key in the CLI.
The deprecated `openai audio translate-live --browser` command still opens the panel.
Choose Microphone or Browser tab, select a target language, then start the session.
For tab capture, choose a browser tab and enable Share tab audio in the browser dialog.
The CLI sends audio only. It does not send the shared video track.
Tab-audio support depends on the browser and operating system.

The page exposes the target language, microphone, output device, playback, and noise reduction controls.
It uses `gpt-realtime-translate` for translation and `gpt-realtime-whisper` for input transcription.
Device selection depends on browser support. Unsupported output selection stays disabled.
Stop session flushes captured audio and waits for final translation updates.
Stop now interrupts that wait and retains received output.
The page reports interrupted capture instead of claiming successful completion.

Original and translated captions appear beside the measured waveform.
Play, Pause, Replay, waveform clicks, and arrow keys use the recording's actual position.
Save audio exports the complete translated WAV. Save transcript exports both caption tracks.
The browser controls the download destination. Filenames derive from translated text.
A failed replacement attempt preserves the previous recording until new translated output arrives.
Clear removes the current browser recording. Browser recordings do not enter speech History.
Ctrl+C closes the local page's connection and removes its private launch file.

## Translate a recording in a script

Use `audio translate` with `gpt-realtime-translate` for a saved recording.
The CLI requires FFmpeg and a named local file with a supported extension, such as `.wav` or `.mp3`.
For Realtime translation, `--file` requires a path. A piped JSON or YAML request can contain that path.

```sh
openai audio translate --file recording.wav --model gpt-realtime-translate
openai audio translate --file recording.wav --model gpt-realtime-translate --target-language fr --response-format text > french.txt
openai --format json audio translate --file recording.wav --model gpt-realtime-translate
```

The CLI sends audio at playback speed and waits for the final translation before printing the text.
It skips playback and Translation History.
The default target language is English. Set `--target-language` to choose another language.
The default response format is JSON. The CLI displays readable text automatically.
Use `--format json` to keep the `{"text":"..."}` object or `--response-format text` for plain text.

The CLI streams audio into `/v1/realtime/translations` and waits for the session to close.
A failed or canceled session exits unsuccessfully without printing partial captions.
Check the exit status before using the output. Ctrl+C returns 130.

### Translate audio from stdin

For raw WAV input, save the bytes in a private temporary directory first.
Use the actual recording extension. Changing a filename does not convert audio.
This Bash or zsh example reads WAV bytes from stdin and removes the temporary file on exit.

```sh
(
  set -e
  stage=$(mktemp -d)
  trap 'rm -f "$stage/recording.wav"; rmdir "$stage"' EXIT
  cat > "$stage/recording.wav"
  openai audio translate --file "$stage/recording.wav" --model gpt-realtime-translate --response-format text
)
```

For transcription without translation, `openai audio transcribe --file - --model gpt-transcribe` accepts audio from stdin.

### Preserve timing and subtitles

OpenAI plans to retire Whisper and `/v1/audio/translations` on [February 26, 2027](https://developers.openai.com/api/docs/deprecations).
Before retirement, keep the source recordings and [export timing data and subtitles](transcript-output.md#preserve-existing-captions).
Realtime translation accepts neither `--prompt` nor `--temperature`. It returns translated text without timestamps or subtitle files.

## Speech History

Speech History groups recordings by local date and shows one prompt row per recording. Date headings use pale sky blue in dark terminals and the darker blue accent in light terminals.
Search History by clip text, voice, format, or local recording date. Search ignores letter case.
Use `today`, `yesterday`, `Oct 28`, or `2026-10-28`.
Combine a date with a voice or format, such as `Oct 28 Coral` or `Oct 2026 WAV`.
Up from the first recording focuses Search. Down selects a matching recording. Enter opens it.
Backspace removes one character. Ctrl+U clears Search.
Roomy terminals show timestamps and details for the selected recording. Press Ctrl+L to show or hide the History folder.
Compact terminals preserve prompt space and keep the selected recording visible.
More actions lists secondary commands and brief descriptions when space permits.
Escape returns to the form.

## Layout

At 60 columns and 24 rows, the draft, settings, and audio share one frame.
A selection marker identifies the active editor, including in monochrome.
The footer names the next Tab destination. Shift+Tab from the script selects playback controls.
For multiline scripts, the heading shows the current line while you edit and the total line count afterward.
Wide, tall terminals reserve a few script lines throughout generation and playback. Longer drafts fill that space as you type.
At 110 columns and 28 rows, Voice studio places the script and Delivery on the left.
The recording monitor on the right keeps the waveform, playback clock, and Play and Save controls together.
Both panes share one command strip above them. Generating a recording keeps the editor and transport in place.
Other framed terminals use the stacked recording view. From 100 columns, that view places Delivery beside the script.
Narrower frames place Delivery below Instructions.
Below 110 columns, Generate speech, History, and More actions share a row when space permits.
Wider frames show Generate speech, recording actions, View command, and Help in one row.
The selection marker moves across this row without shifting neighboring actions.
Help groups shortcuts by Compose, Audio, and View command. Small terminals show scrolling controls when the list exceeds the available height.
Clear form uses amber because it resets the draft. Last error uses red when recovery details are available.
The focused action has a selection marker. In color terminals, it also has a selected background.

The Batch browser’s thin divider sits below the command strip in the studio. It separates the form and player in the stacked view.
Before generation, the framed player shows “No recording yet,” Play, Save, and a zero timer.
The form and player controls keep their positions while the waveform fills the space above the controls.
Playback and Save shortcuts explain that speech must be generated first.
The idle player shows a quiet horizontal rail. Its position stays fixed as the waveform fills in.
The heavier elapsed line joins the thinner remaining line directly below the playhead. The clock below the rail shows the current time and duration.
Recordings without a measured duration show an unknown timer and retain their Save action.
One blank row separates the recording details from the waveform when space permits.
The playback status starts with a stationary dot. Generating, Playing, Paused, Stopped, and Completed use a filled dot. Other states use an open dot.
Generating and Playing appear in blue.
Paused and Stopped appear in amber. Playback completion and seeking to the end both show a green Completed status. Monochrome shows the same labels.
Measured audio uses a continuous centerline and a seek rail with exact endpoints.
The playhead follows playback through silence. Elapsed bars and rail use green. Upcoming bars use the secondary text color.
Long bars fade toward both tips. Their shades reflect peak heights between terminal half-cell steps.
Short bars keep their contrast. Elapsed time uses blue.
The playhead uses the primary text color in every playback state.
The change in line weight stays visible in monochrome.
The studio clock aligns with the rail’s start. Play and Save sit below it.
The stacked view puts Play, Save, and the clock in one row when space permits.
When the timer needs more space, it moves above the actions and aligns with the final marker.
Save opens the destination picker. A successful export adds its path below the actions.

Smaller terminals use stacked controls. The minimum terminal size is 40 columns and 12 rows.
Shortcut keys use the accent color. Their descriptions use the secondary text color.
