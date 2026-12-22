# Image generation and saving

```sh
openai images generate --prompt "A tiny orange robot"
openai images generate --prompt "A tiny orange robot" --name robot --count 2
openai images generate --prompt "A tiny orange robot" --output-dir "~/Downloads"
openai images generate --prompt "A tiny orange robot" --model gpt-image-2.6-flare
openai images generate --prompt "A tiny orange robot" --output-format webp
openai --format json images generate --prompt "A tiny orange robot" --model gpt-image-2.6-sunburst
```

Run `openai images generate` without flags in a terminal to choose a prompt,
model, size, quality, background, file type and image count. The picker starts
with the CLI's default model, a 1024 × 1024 image, automatic quality and
background, PNG and one image. Enter generates from the prompt; use the arrow
keys or Tab to move through settings. Ctrl+P prints the command without
requesting an image, and Ctrl+C exits. Command previews and Ctrl+P support Bash,
zsh, fish and PowerShell 7. In other or unidentified shells, generation remains
available, but command printing is disabled with an explanation in the picker.

Under **More options**, choose an editable prompt template or set advanced options.
Sunburst 2.6 and Flare 2.6 offer complexity, GIF timing, and SVG author settings.
GIF and SVG availability depends on your project. Select **Size / aspect** for presets or custom dimensions on supported models.
Select **Link dimensions** to keep the current aspect ratio when changing one dimension.
Choose **Load account models** in the model menu to list visible image-family IDs.
You can also run `openai images models --account` or enter an exact model ID.
The public model list reports visibility. Image generation also requires model access and quota.

An optional [Tab shortcut](image-picker-shortcuts.md) opens the same picker in
Bash 4.3+, zsh and fish. Other shells use Enter.

After generation, the picker keeps your prompt and settings below the saved result.
In iTerm2, the mouse wheel and trackpad scroll terminal history, including after Ctrl+C.
Use the arrow keys in **Images** to browse the gallery.
Focus **Images** and press Enter to **Expand** the selected image.
In supported Konsole sessions, Expand uses a temporary screen with native image pixels.
Resize the terminal while Expand is open to refit the image.
Press Esc to return to the picker with your draft, settings, and selection intact.
New results stay available without replacing the image you are viewing.
Disabled previews remain disabled. Press O for **Open copy** to view a verified image in the
desktop viewer. Studio refreshes one copy per image in the user cache under
`openai/image-previews`. It can remain there after Studio exits or history is
cleared. Reopening replaces edits made to the copy. Open the original path directly
if you want to edit the saved file.
The expanded image does not remain in terminal history after you close Expand.
Expand does not require a patched Konsole build or `OPENAI_KONSOLE_IMAGES=1`.

Reopening restores your latest draft, including the prompt, image settings, and
chosen save folder. Drafts save before deliberate requests and when you exit
after editing. Clearing the prompt also clears the saved description.

Drafts stay in your user configuration folder. Reopening never submits a request.
With multiple edited sessions, the last successful save replaces the whole draft.
Forced termination or power loss can discard unsaved edits.

Choose **Save to** to use the default folder, current directory, or another
existing folder. Tab completes folder names. Draft storage is optional: if a
draft cannot be written, a warning appears and generation can still continue.
Unknown or unreadable drafts are left alone.
Explicit image flags, output formats, piped input and redirected output retain
the direct command behavior described below.

Generation uses API credits and requires access to the chosen model. The CLI's
default for saving is the exact ID `gpt-image-2.6-sunburst`. This is a preset,
not a guarantee of access or quota. When neither `model` nor `response_format`
is supplied, it requests one PNG, automatic size, quality, background and
moderation, no partial images, and no streaming. Flags and merged JSON/YAML
stdin override individual defaults, including explicit nulls. An explicit
model retains API defaults for omitted settings. Explicit `dall-e-2` and
`dall-e-3` requests use `b64_json` when the response format is omitted.

The default folder, `~/Downloads/gpt-images/`, is created when needed.
`--output-dir` must already exist and be writable. Prompt-derived names use up
to eight words and 80 UTF-8 bytes; prompts without usable text use a timestamp.
`--name` accepts a filename, with an optional image extension, but no path.
Existing filenames get suffixes such as `-2`. Before requesting images, the CLI
checks that the name leaves room for numbering and the longest image extension
on the output filesystem. If it is too long, choose a shorter `--name`;
explicit names are not truncated. PNG, JPEG and WebP container
signatures determine extensions; image bytes are preserved without re-encoding.
Every completed path is printed. A failed batch keeps completed files and
removes only its incomplete files. Check the output folder before regenerating.

Automatic and text output save on terminals and in pipes. Explicit data formats
(`json`, `jsonl`, `yaml`, `raw`, `pretty`, `explore`), `--transform`,
`--raw-output`, and `--response-format url` bypass saving and CLI defaults.
These options cannot be combined with `--name` or `--output-dir`. URLs are
returned as API data and are never downloaded. `--output-format` chooses the
image encoding; it is separate from the CLI's `--format`.

`--stream true` saves only the completed image. Positive `--partial-images`
selects streaming when saving and shows temporary progress previews. An explicit
false or null stream conflicts with positive partials. Streaming supports one
final image, and `--max-items` cannot truncate a saving stream. For API events,
use an explicit data format and `--stream true`. An incomplete stream fails
without claiming that an image was saved.

## Saved result history

Press Ctrl+Y in Images Studio to open the current project's local history.
Choose a result with the arrows. Enter shows its settings, sources, usage, and output path.
Press R to restore settings without submitting. E copies the verified result into the private
`openai/image-attachments` cache for editing. The draft keeps that copy even if
the original changes or you clear history.
G restores one result to the gallery. A restores all. X clears the gallery.
C asks before clearing history. Delete removes the selected image from the active gallery when the gallery has focus.
These actions keep the original image files.

Pin a result with P. Select another and press V to compare them.
Use + and - to zoom the center of either view. Escape returns to history.

```sh
openai images history
openai images history path latest
openai images history show latest
openai images history recipe latest --language python
openai images history export latest 2 > second.png
openai images history clear --yes
```

Use a full record ID instead of `latest` to select a specific result. Variants start at 1.
Use `openai images history --pager` to read the list in your terminal pager.
Recipe exports support JSON, curl, Python, and Node.js.
Image export verifies the saved checksum before writing bytes to stdout.
JSON output without saving creates no history record.

History stores private metadata for 30 days under the CLI configuration directory.
It records prompts, request settings, local source paths, saved paths, checksums, and available token counts.
Metadata expires when you next use history or save images. Original files stay in their chosen directory.
Set `OPENAI_IMAGE_HISTORY=off` to disable new records.
Select the same endpoint, organization, and project to see the same history.
Without an explicit project, the current API key also selects the local scope.

## Editing and variations

OpenAI retired the `images create-variation` endpoint. The CLI shows an edit command before uploading an image.
Custom providers that implement variations still receive the original request.
To create a variation, use `images edit` with a GPT Image model and a prompt:

```sh
openai images edit --image photo.png --prompt "Make the sky purple"
openai images edit --image photo.png --prompt "Trace the outline" --output-format svg --name outline
openai images edit --image first.png --image second.png --mask mask.png --prompt "Add a purple sky"
openai images edit --image photo.png --prompt "Make the sky purple" --name result --count 2
openai images edit --image photo.png --prompt "Make the sky purple" --stream true
openai images edit --image "photo.png" --prompt "Create a variation of this image" --name variation
openai --format json images edit --image photo.png --prompt "Make the sky purple"
```

Edits use the same saving folder, filename overrides, collision protection
and explicit-format opt-outs as generation. Source images
and masks are uploaded without being rewritten; saved results are new files.
Editing names come from the prompt.

Eligible projects can save one SVG from PNG, JPEG, or WebP input with a supported model.
Use a local image or an existing image reference. Omit streaming, partial images, and output compression.
If your project has SVG model selection enabled, set `--svg.model` to your author model ID.

For GPT Image edits, `--moderation auto` uses standard content filtering.
Use `--moderation low` for less restrictive filtering.
Both settings work with local files and image references.
If you omit the setting, the API applies its default (`auto`).

Local files use multipart uploads. Image references use the [JSON edit API](https://developers.openai.com/api/reference/resources/images/methods/edit).
Use a JSON request file or stdin for the complete JSON edit body, including optional mask or markup references.

```sh
openai images edit --reference file-example --prompt "Make the sky purple"
```

Use an HTTPS URL or a file ID. Repeat `--reference` for additional sources in order.
Reference objects such as `'{"file_id":"file-example"}'` also work.
Explicit models and nulls keep
the existing request semantics. In multipart requests, explicit null fields
retain their existing empty form-part encoding rather than acquiring defaults.

In Images Studio, press F4 to open the local attachment editor. Open the private launch page in current desktop Chrome or Edge.
Choose, paste, or drop PNG, JPEG, or WebP images.
Select the first image to add marks with the pen, text, shapes, or eraser.
Use **Use attachments** to keep your selection and return to Studio.
Use a GPT Image 2.5 or 2.6 model to submit an annotation.
Studio keeps the annotation if you switch models. Remove it to submit a source-only edit on an older model.
The editor stores new input copies and PNG markup in your private `openai/image-attachments` cache directory.
Ctrl+G submits the edit after you review the prompt and settings.
Escape in Studio cancels the attachment editor.

Streamed edits save only the final image. `--partial-images 1`, `2` or `3`
enables streaming and displays progress previews where supported.
Explicit `--format json` preserves the original responses or edit events and
makes no saved files. Model-discovery default markers remain separate work.
Use `openai images edit --help` for every request setting.

## Inline previews

Request progress while an image is generated or edited:

```sh
openai images generate --prompt "A tiny orange robot" --partial-images 2
openai images edit --image "photo.png" --prompt "Make the sky purple" --partial-images 2
# Allow sharp progress and final previews in a local Apple Terminal tab.
openai images generate --prompt "A tiny orange robot" --partial-images 2 --inline on
```

The existing `--partial-images` flag now displays up to the requested number of
intermediate images. Only the completed image is saved to the output folder.
Progress images decode in memory. Duplicate or out-of-range preview indexes are
ignored. An unavailable progress preview prints one notice beside the progress
on stdout and the CLI continues waiting for the final image. Stderr remains
available for structured errors. Cancellation, stream errors, output failures
and failed font restoration still stop the command.

Progress uses the same terminal capability as the final preview. Kitty/iTerm
use native graphics. In local Apple Terminal, `--inline on` or a saved
`openai images inline on` preference allows sharp image-font previews, preserving
ordinary text and the tab's font size and profile. `auto` retains the color
approximation.

Sharp progress previews keep private cached images and immutable font entries
so later previews do not replace pictures already in scrollback. These are
preview caches, not generated files in the output folder. Before adding a new
progress entry, the CLI leaves capacity for a final image in the current font.
If sharp preparation fails or would consume that capacity, one notice is shown
and the CLI waits for the final image instead of substituting blocky progress.
Font changes or another command can still affect final-preview availability;
the final image is saved even when its optional preview is unavailable.

`--inline off`, pipes and CI skip progress rendering and decoding. The API may
return fewer partial images than requested, including a final image without any
partials.

Color-block previews are intentionally low resolution and use a 256-color
palette. Their size and proportions use the terminal's reported cell dimensions
when available. If that metadata is missing or ambiguous, the renderer estimates
cells as twice as tall as wide; unusual font spacing can still affect the
approximation. Native Kitty/iTerm previews retain full image pixels and let the
terminal preserve their aspect ratio. None of these display choices resizes the
saved original.

Sharp font previews also fit their allocated character rows within the window.
The CLI checks again after preparing the font and recalculates any final-image
fallback after a resize. An older preview already in scrollback may still wrap
when the window becomes narrower; existing character mappings are not replaced.

Streaming supports one final image. Positive partial counts enable streaming
when saving unless `stream` is explicitly false or null, which is rejected.
Explicit API formats retain API events and require `--stream true`. Use
`--max-items -1` or omit it when saving so an event limit cannot hide the final
image. The 64 MiB/16 megapixel preview bounds apply only to rendering; they do
not limit final-image saving or API output.

After saving and printing the paths, interactive terminals can show the finished
images. The original saved bytes are unchanged. Saving to a pipe still prints
paths, without graphics, font changes or preview caches.
If another program changes a saved image before it is displayed, the CLI skips
that preview and warns you to check the output file.

```sh
openai images generate --prompt "A tiny orange robot" --inline off
openai images generate --prompt "A tiny orange robot" --inline on
```

Without a saved preference, `--inline auto` is the default on generation and
edits. Kitty and Ghostty use the Kitty graphics protocol; iTerm2 and WezTerm
use the iTerm protocol.

Warp uses the Kitty graphics protocol on local macOS and Linux sessions with
`TERM_PROGRAM=WarpTerminal`. Generation, progress and saved-image previews use
the same renderer. No extra setting is required. `--inline off` still disables
automatic previews; pipes, CI and multiplexers keep their existing behavior.
Other CLI platforms retain the color-block fallback when available.
[Warp documents image-protocol support on macOS and Linux](https://docs.warp.dev/terminal/more-features/files-and-links).
Detected WSL and SSH sessions retain the color-block fallback when available,
including with `--inline on`. The CLI checks `WSL_DISTRO_NAME`, `WSL_INTEROP`,
`SSH_CONNECTION`, `SSH_CLIENT` and `SSH_TTY`. Its host operating system cannot
establish which Warp platform displays the output in these sessions.

VS Code requires a separate opt-in. Its terminal identity does not indicate
whether its optional image renderer is active. First enable
`terminal.integrated.enableImages` in VS Code and ensure GPU acceleration is
available. Open a new terminal after changing these settings.
Then, in that VS Code terminal, opt in for a command:

```sh
env OPENAI_VSCODE_IMAGES=1 openai images preview "photo.png" # Bash, zsh or fish
```

`OPENAI_VSCODE_IMAGES` must be exactly `1`, with `TERM_PROGRAM=vscode`. This
asserts that you enabled image support; the CLI cannot verify the setting or a
working renderer. An incorrect or stale assertion can produce no visible image.
Unset it when image support is disabled. Without the assertion, `auto` and `on`
keep the existing color-block fallback when available. `--inline off` still
disables automatic previews. The opt-in also applies to generation and progress
previews. It never reads terminal replies or changes VS Code settings.

VS Code sizes the image using its current viewport and actual cell dimensions,
without the usual 64-column cap or upscaling small images. Resize, then preview
again to fit a new window.
The CLI sends original pixels and transparency as PNG. VS Code controls
displayed scaling and compositing. Its image storage limits can evict older
images. Images do not survive a window reload. The image addon can silently
drop PNG payloads over 32 MiB or images at or above 16,777,216 pixels.
It can also drop very thin images below a text cell.
These renderer limits do not limit API responses or
saved originals. See [VS Code image support](https://code.visualstudio.com/docs/terminal/advanced#_image-support).
VS Code requires ConPTY v2 or later for these images on Windows. Windows and
remote sessions require separate rendering checks; an opt-in or successful write
is not proof of visible rendering there.

Konsole supports an interactive viewer for saved images without the upstream
resize fix:

```sh
openai images preview --interactive "photo.png"
```

The viewer uses a separate screen and redraws after resizing. Press `q` or
Escape to close it and restore the previous screen. The viewed image does not
remain in terminal history. The original file stays unchanged.

This mode requires terminal input and output, Konsole 22.04 or newer, and a
macOS or Linux CLI host. Run outside CI and multiplexers. Konsole must supply
its own `KONSOLE_VERSION`, with `TERM_PROGRAM` unset. Do not combine
`--interactive` with `--inline`. This mode does not require
`OPENAI_KONSOLE_IMAGES`. Native validation covers unpatched Konsole 23.08.5 on
Linux/X11; other versions and desktop configurations need separate checks.

Static Konsole previews require an explicit opt-in. Use a build containing the resize and
scrolling fix from [Konsole merge request !1339](https://invent.kde.org/utilities/konsole/-/merge_requests/1339).
Unpatched builds can crop earlier previews after resizing or lose previews
during scrolling. No released minimum version for this fix is established.
Inside that patched Konsole, opt in for a command:

```sh
env OPENAI_KONSOLE_IMAGES=1 openai images preview "photo.png" # Bash, zsh or fish
```

`OPENAI_KONSOLE_IMAGES` must be exactly `1`. This asserts that the current Konsole
contains the fix; the CLI cannot verify the patch from the terminal version.
Konsole must supply its own `KONSOLE_VERSION`, with `TERM_PROGRAM` unset.
The CLI accepts six-digit versions starting at `220400` for protocol support.
That check does not establish resize compatibility. Existing Kitty, Ghostty,
and explicit `TERM_PROGRAM` identities retain their own selection rules.
Use the assertion only in the patched Konsole, rather than exporting it globally.

The opt-in applies to local preview, generation, and progress previews.
Native Konsole previews require the CLI to run on macOS or Linux.
Other CLI platforms retain the existing fallback, including when the opt-in is set.
Without the opt-in, `auto` and `on` retain the existing color-block fallback when available.
`--inline off`, redirected output, CI, and multiplexer restrictions still apply.
The CLI reuses the iTerm PNG protocol with its usual 64-column maximum and
viewport sizing. Saved originals remain unchanged. Patched Konsole fits existing
previews after resizing, including after the CLI exits.
The CLI does not read terminal replies or change Konsole settings.
Native validation covers Linux/X11; Wayland, remote sessions, and other desktop
platforms require separate rendering checks.
Track the remaining upstream work in [issue #448](https://github.com/openai/openai-cli/issues/448).

Other color terminals show a labeled color-block approximation. `NO_COLOR` or
`CLICOLOR=0` disables that approximation, while native image graphics remain
available. Basic terminals keep the saved path without a preview.

`--inline on` explicitly allows the image-font path in a local Apple Terminal
tab. It registers a generated font containing image strips, preserving ordinary
text metrics, point size and profile settings. macOS may request Terminal
Automation permission. Without this opt-in, Apple Terminal uses color blocks.
Each tab has an immutable image gallery; a full gallery keeps earlier previews
and uses a fallback. Open another tab for more sharp previews. Setup and repair
commands are separate work.

Failed preparation removes only the new cache files it created. If font
registration may have succeeded, the CLI retains that attempt and falls back
for different images or font settings. Retry the same saved image and settings,
or open a new tab. Earlier previews and saved originals are retained.

In a local tmux pane on macOS or Linux, the CLI can send full-resolution previews to Ghostty.
The pane needs color, UTF-8, one attached Ghostty client, a visible unlinked window and enabled passthrough.
The CLI uses color blocks in copy mode or when another pane fills the window.
After reattaching, allow a moment for the gallery to resend the preview to the new Ghostty client.
Switching windows or resizing during transfer can interrupt a preview. Retry the saved file if this happens.
The CLI never changes tmux settings. To retry a saved image in a trusted pane, run these commands.

```sh
tmux set-option -p allow-passthrough on
openai images preview ~/Downloads/gpt-images/example.png
```

Passthrough lets programs in that pane send control sequences directly to your terminal.
Other multiplexed sessions, including tmux over SSH, use color blocks when available.
Apple image fonts require a local session without a multiplexer.
Native Kitty rendering can work over SSH when the terminal forwards its identity.

Pipes, CI and `TERM=dumb` never render previews, even with `--inline on`.
Explicit API formats and other saving opt-outs never render graphics.

Optional previews are limited to 64 MiB and 16 megapixels. Except for VS Code's
terminal-controlled sizing, they must fit at a width of at least one cell.
Larger or unusually tall images remain
saved in full; the CLI explains why they could not be displayed. Preview decoding
and font failures keep the saved files. Follow the printed path instead of
paying to generate the image again. No separate viewer is opened.

## Progress regression recording

The terminal-only tests use a synthetic loopback SSE server and a sized PTY.
An observer releases the final response only after both partial previews arrive.
Build and run them without API credentials:

```sh
go test -c -o /tmp/image-progress-images.test ./internal/commands/images
go test -c -o /tmp/image-progress-main.test ./cmd/openai
python3 scripts/check-image-progress.py /tmp/image-progress-images.test /tmp/image-progress-main.test /tmp/image-progress-evidence
```

`scripts/demos/record-image-progress.sh` records a before/after comparison using
the shared fixture server and capture lifecycle. Its five arguments are the
before binary, after binary, their full commit IDs, and an empty output directory
outside the repository. Set `DEMO_API_BINARY` to a binary built from
`./scripts/demos`. Generated PNGs, GIFs and terminal captures stay outside Git.

## Saved images and preferences

```sh
openai images preview "path/to/image.png"
openai images preview --inline on "path/to/image.png"
openai images preview --interactive "path/to/image.png" # Live Konsole viewer
openai images inline off
openai images inline on
openai images generate --prompt "A tiny orange robot" --inline auto
```

`images preview` displays an existing PNG, JPEG or WebP using the same renderer.
It needs no API key, makes no request, and leaves the original untouched.
Static previews do not read stdin. The interactive Konsole viewer reads keyboard input.
It works even when automatic previews are off. Explicit
preview defaults to `auto`; `--inline on` also permits Apple Terminal image-font
activation. Unsupported formats, output redirection, and images that cannot fit
the terminal return an error. `--format-error` and `--transform-error` still
control those errors. Local image commands accept `--format auto` or `text`,
but reject data formats, `--transform` and `--raw-output`.

Resize the window and run preview again to fit its current dimensions. A new
Apple Terminal preview width receives new glyph assignments; earlier mappings
and saved originals stay unchanged. Existing text rows can still wrap when the
window narrows. Each new width uses gallery capacity. A full gallery retains
earlier previews and falls back as described above; it never evicts them.

`images inline on|off` remembers the automatic preview setting across runs.
Turning it on also permits image-font activation in local Apple Terminal.
An explicit `--inline auto`, `on` or `off` overrides the saved setting for that
command. Turning previews off does not disable saving or explicit local preview.

The only setting file is `openai/image-preferences.json` inside the operating
system's user configuration directory: `~/Library/Application Support` on
macOS, `%AppData%` on Windows, and `$XDG_CONFIG_HOME` (or `~/.config`) on Linux.
Writes replace it atomically. Invalid, unknown or unreadable settings are kept;
automatic saving prints a warning and skips the preview. Use an explicit
`--inline` value to override them once, or move an invalid setting file aside
before saving a new preference. Other CLI settings and preview caches are not
rewritten. Existing global API configuration validation still runs for these
local commands, so stale base URL or mTLS settings may need correcting first.

## Save images from Responses

Add `--image-output-dir DIRECTORY` to `openai responses create` or `openai responses retrieve`.
The directory must exist. The flag saves completed image tool results and preserves normal response output.
In an interactive terminal, the saved paths appear after the Response. A relative output directory keeps those paths short.
For example, save images from a stored response to the current directory:

```sh
openai responses retrieve resp_example --image-output-dir .
```

For a new response, include the image generation tool in the request.
For streaming, set the tool’s `partial_images` option to receive progress previews.
A compatible interactive terminal can display previews. Pipes and structured output retain their normal contents.
The CLI saves each completed image once per invocation, even when multiple stream events contain it.
The CLI adds a numeric suffix to a new filename when a file already exists. Cancellation preserves completed files and discards unfinished images.
