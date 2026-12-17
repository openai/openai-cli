"""Keep a real zsh in control of submitting a typed help draft."""
from contextlib import suppress
import errno
import fcntl
import os
from pathlib import Path
import pty
import select
import shlex
import signal
import struct
import sys
import tempfile
import termios
import time

binary, zsh, group = sys.argv[1:]
prompt = b"draft-test % "
cursor = b"\x1b[6n"
position = b"\x1b[1;1R"
paste_begin = b"\x1b[200~"
paste_end = b"\x1b[201~"


def check(kind, edit_before_reply=None, *, edit_after_reply=b"", expected_edit=b"", gap=None, reply_delay=.05, split_at=0):
    with tempfile.TemporaryDirectory(prefix="help-draft-") as tmp:
        home = Path(tmp)
        launcher = home / "openai"
        launcher.write_text("#!/bin/sh\nexec " + shlex.quote(binary) +
                            ' -test.run=^TestMainDispatchProcess$ -- openai "$@"\n')
        launcher.chmod(0o700)
        (home / ".zshrc").write_text("""
PS1='draft-test %% '
unsetopt prompt_cr
# Finish generating the integration before starting the interactive test.
# A process substitution can keep extra descriptors open in the shell.
openai @completion zsh --suggestions --suggestions-only > "$HOME/integration.zsh" || exit 1
source "$HOME/integration.zsh"
(( $+functions[openai] )) || exit 1
record_buffer() { builtin print -rn -- "$BUFFER" > "$HOME/recorded"; BUFFER=''; : > "$HOME/ready"; }
zle -N record_buffer
bindkey '^]' record_buffer
bindkey -l > "$HOME/maps-before"
preexec() { builtin print -r -- "$1" >> "$HOME/submitted"; }
""")
        pid, fd = pty.fork()
        if not pid:
            # The shell deliberately disables draft capture if the caller
            # owns any of FDs 5-9. Only the new PTY child needs them free.
            os.closerange(5, 10)
            rows = {"scroll-navigation": 24, "last-page": 120}.get(kind, 34)
            fcntl.ioctl(0, termios.TIOCSWINSZ, struct.pack("HHHH", rows, 120, 0, 0))
            os.execve(zsh, [zsh, "-di"], dict(PATH=tmp + ":/usr/bin:/bin", HOME=tmp, ZDOTDIR=tmp,
                        TERM="xterm-256color", TERM_PROGRAM="Apple_Terminal", LANG="en_US.UTF-8",
                        OPENAI_CLI_MAIN_DISPATCH_PROCESS="1", OPENAI_CLI_NO_UPDATE_CHECK="1",
                        OPENAI_CLI_NO_AUTO_UPDATE="1", OPENAI_BASE_URL="http://127.0.0.1:1",
                        HISTFILE="/dev/null"))
        raw = bytearray()
        answered_cursor = 0
        manual_reply = kind in ("silent-escape", "reply-in-command", "late-admission", "split-command", "probe-deadline",
                                "late-navigation", "split-navigation", "early-burst", "fallback-edit",
                                "split-shortcut", "idle-shortcut", "scroll-navigation", "expired-burst",
                                "edit-after-rejection", "end-handoff", "wheel-before-reply", "expired-edit",
                                "held-escape", "rejected-handoff", "rejected-paste", "navigation-escape",
                                "shortcut-escape", "early-unicode", "split-navigation-key", "pending-arrow",
                                "unconfirmed-key", "reply-escape", "split-handoff-key",
                                "fallback-escape", "reject-before-text", "last-page")
        auto_cursor = not manual_reply

        def read_until(predicate):
            nonlocal answered_cursor
            deadline = time.monotonic() + 5
            while not predicate():
                if time.monotonic() >= deadline:
                    raise AssertionError(f"{kind}: expected terminal state did not arrive "
                                         f"(prompts={raw.count(prompt)}, queries={raw.count(cursor)}, "
                                         f"replies={answered_cursor}, submitted={(home / 'submitted').exists()}, "
                                         f"pager={b'Scroll or use arrows' in raw})")
                if select.select([fd], [], [], .025)[0]:
                    raw.extend(os.read(fd, 65536))
                while auto_cursor and answered_cursor < raw.count(cursor):
                    if kind == "type" and answered_cursor == 0:
                        # A whole reply can arrive after the first 200ms tick.
                        time.sleep(.32)
                        os.write(fd, position)
                    elif kind == "split-admission" and answered_cursor == 0:
                        os.write(fd, position[:1])
                        time.sleep(.4)
                        os.write(fd, position[1:])
                    else:
                        os.write(fd, position)
                    answered_cursor += 1
        try:
            read_until(lambda: prompt in raw)
            os.write(fd, b"openai\r")
            if manual_reply:
                read_until(lambda: cursor in raw and b"Scroll or use arrows" in raw)
            else:
                read_until(lambda: b"Start typing your next command" in raw)
            assert b"Esc: quit" not in raw
            assert b"START HERE" in raw
            auto_cursor = False
            queries = raw.count(cursor)
            if kind == "early-burst":
                time.sleep(.1 if gap is None else gap)
                os.write(fd, edit_before_reply)
                time.sleep(reply_delay)
                os.write(fd, position + edit_after_reply)
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, position)
                expected = expected_edit
            elif kind == "expired-burst":
                time.sleep(gap)
                first_write = time.monotonic()
                os.write(fd, edit_before_reply)
                if edit_after_reply:
                    time.sleep(reply_delay)
                    os.write(fd, edit_after_reply)
                    gap = (gap, round(time.monotonic() - first_write, 3))
                read_until(lambda: raw.count(cursor) > queries)
                expected = b""
            elif kind == "edit-after-rejection":
                os.write(fd, b"echo\x1b[F")
                read_until(lambda: raw.count(cursor) > queries)
                expected = b"pwd"
                os.write(fd, expected)
            elif kind == "last-page":
                # The leading Space reaches the bottom. The rest of the
                # discarded command still owns the first byte of F3.
                os.write(fd, b" jq . file\x1b")
                read_until(lambda: b"\x1b[?1000l" in raw)
                time.sleep(1.2)
                os.write(fd, b"ORpwd")
                expected = b""
            elif kind == "unconfirmed-key":
                # A pause in one key must not split the command, whether
                # the terminal answered during the shortcut or stayed silent.
                os.write(fd, b"jq" + edit_before_reply)
                if gap:
                    # The first read after Escape can itself be partial.
                    if split_at:
                        time.sleep(.1)
                        os.write(fd, edit_after_reply[:split_at])
                        edit_after_reply = edit_after_reply[split_at:]
                    time.sleep(gap)
                else:
                    time.sleep(.35)  # Between edit idle and the lone Escape deadline.
                os.write(fd, edit_after_reply)
                if expected_edit:
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, position)
                expected = expected_edit
            elif kind == "fallback-escape":
                time.sleep(gap)  # Exercise both sides of the admission timeout.
                os.write(fd, edit_before_reply)
                time.sleep(.05)
                os.write(fd, b"\x1b")
                time.sleep(.45)
                expected = b"OFFLINE=1 echo hi"
                os.write(fd, expected)
            elif kind == "reject-before-text":
                os.write(fd, position)
                read_until(lambda: b"Start typing your next command" in raw)
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, b"\x15\x1b")
                time.sleep(.3)
                os.write(fd, b"ORpwd" + position)
                expected = b""
            elif kind == "reply-escape":
                # No more input, including replies to any subsequent query.
                os.write(fd, position + b"\x1b")
                expected = b""
            elif kind == "split-handoff-key":
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, b"echo bad" + edit_before_reply)
                time.sleep(.9)  # Also outlast the lone Escape timeout.
                os.write(fd, edit_after_reply + b"pwd")
                expected = b""
            elif kind == "navigation-escape":
                if edit_before_reply:
                    os.write(fd, position)
                    read_until(lambda: b"Start typing your next command" in raw)
                time.sleep(.1)
                os.write(fd, b"\x1b")
                time.sleep(.35)
                # Send the second Escape as a complete CSI-u key. The
                # controlled clock test also splits the two bare Escapes
                # across reads and checks the original 50 and 100 ms gaps.
                os.write(fd, b"jq\x1b[27u . response.json")
                expected = b""
            elif kind == "pending-arrow":
                os.write(fd, b"g" + position + b"\x1b")
                time.sleep(.125)
                os.write(fd, b"[B")
                time.sleep(.35)
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, position)
                expected = b""
            elif kind == "split-navigation-key":
                if edit_after_reply:
                    os.write(fd, position)
                    read_until(lambda: b"Start typing your next command" in raw)
                os.write(fd, b"\x1b")
                if edit_after_reply:
                    read_until(lambda: raw.count(cursor) > queries)
                time.sleep(gap or .125)
                os.write(fd, edit_before_reply)
                # Answer either the pending probe or the Escape query. A
                # navigation key must leave help running until the real quit.
                os.write(fd, position)
                time.sleep(.35)
                assert os.tcgetpgrp(fd) != pid, f"fragmented navigation closed help, key={edit_before_reply!r}, gap={gap}"
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries + int(bool(edit_after_reply)))
                os.write(fd, position)
                expected = b""
            elif kind in ("rejected-handoff", "rejected-paste", "shortcut-escape", "early-unicode"):
                # Queue the shortcut, reply and edit in order. A scheduling
                # pause between writes can otherwise expire admission before
                # this test has even sent the input it intends to fragment.
                prefix = b"jq" + position
                if kind == "shortcut-escape":
                    os.write(fd, prefix + b"\x1b")
                    time.sleep(.22)
                    os.write(fd, b"pwd")
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, position)
                elif kind in ("rejected-paste", "early-unicode"):
                    os.write(fd, prefix + b"\x1b[F")
                    read_until(lambda: b"Start typing your next command" in raw)
                    rejected = b"\xc3\xa9cho old" if kind == "early-unicode" else paste_begin + b"echo old" + paste_end
                    cut = len(edit_before_reply) if edit_before_reply else len(rejected) - len(paste_end)
                    os.write(fd, rejected[:cut])
                    if gap:
                        time.sleep(gap)
                    os.write(fd, rejected[cut:] + edit_after_reply)
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, paste_begin + b"pwd" + paste_end + position)
                else:
                    # Use one real write for the rejected edit. The controlled
                    # clock test checks a separate suffix at 80 ms.
                    os.write(fd, prefix + (edit_before_reply or b"") + b"\x1b[F . response.json")
                    read_until(lambda: raw.count(cursor) > queries)
                    assert b"Start typing your next command" in raw, "rejected edit missed admission"
                    # Check the actual handoff. If it starts too early, the
                    # rejected edit consumes pwd. The Go clock test checks
                    # the exact 200 ms boundary independently of PTY latency.
                    os.write(fd, b"pwd" + position)
                expected = b"pwd"
            elif kind == "held-escape" and gap is not None:
                time.sleep(.35)
                os.write(fd, position)
                read_until(lambda: b"Start typing your next command" in raw)
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, b"\x1b")
                time.sleep(gap)
                before = edit_before_reply or b"jq"
                # After the final handoff reply, zsh owns even an editing
                # key in the same write. Ctrl-U should clear the line.
                os.write(fd, before + position + (edit_after_reply or b" . response.json"))
                expected = expected_edit if edit_after_reply else before + b" . response.json"
            elif kind in ("wheel-before-reply", "expired-edit", "held-escape"):
                time.sleep(.1)
                if kind == "wheel-before-reply":
                    if edit_before_reply:
                        os.write(fd, b"gq" + edit_before_reply)
                        time.sleep(.35)
                        os.write(fd, edit_after_reply)
                    else:
                        os.write(fd, b"gq")
                        time.sleep(.05)
                        os.write(fd, b"\x1b[<64;1;1M")
                        time.sleep(.2)
                    expected = b"pwd"
                elif kind == "held-escape":
                    os.write(fd, b"q")
                    time.sleep(.08)
                    os.write(fd, b"\x1b")
                    time.sleep(.17)
                    expected = b"jq . response.json"
                else:
                    os.write(fd, b"echo\x1b[F")
                    time.sleep(reply_delay)
                    expected = b"jq . response.json"
                os.write(fd, position)
                time.sleep(.1)
                if kind == "wheel-before-reply":
                    os.write(fd, expected)
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, position)
                else:
                    # A terminal cannot send the handoff reply until the
                    # pager asks for it. Under load a fixed sleep can put
                    # this second report in the input stream before its query.
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, b"jq" + position + b" . response.json")
            elif kind == "end-handoff":
                os.write(fd, b"g\x1b[F")
                time.sleep(.15)
                os.write(fd, position)
                time.sleep(.1)
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, b"jq" + position + b" . response.json")
                expected = b"jq . response.json"
            elif kind == "scroll-navigation":
                time.sleep(.5)
                os.write(fd, b"g")
                time.sleep(.05)
                os.write(fd, edit_before_reply)
                time.sleep(.05)
                os.write(fd, position)
                time.sleep(.5)
                assert os.tcgetpgrp(fd) != pid, f"{edit_before_reply!r} closed help"
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, position)
                expected = b""
            elif kind == "split-shortcut":
                time.sleep(.5)
                os.write(fd, b"g")
                time.sleep(.05)
                if gap is None:
                    os.write(fd, position + b"q")
                else:
                    os.write(fd, position)
                    time.sleep(gap)
                    os.write(fd, edit_before_reply or b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, position)
                expected = b""
            elif kind == "idle-shortcut":
                expected = b"git status"
                time.sleep(.5)
                os.write(fd, b"gq")
                time.sleep(.25)
                os.write(fd, expected)
                time.sleep(.1)
                os.write(fd, position)
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, position)
            elif kind == "fallback-edit":
                time.sleep(.5)
                os.write(fd, b"g")
                time.sleep(.6)
                os.write(fd, position)
                time.sleep(.3)
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, b"echo bad" + position + b"\x15pwd")
                expected = b"pwd"
            elif kind == "late-navigation":
                expected = b"git status"
                time.sleep(.5)
                os.write(fd, b"g")
                time.sleep(.05)
                os.write(fd, b"\x1b")
                time.sleep(.45)
                os.write(fd, expected)
                time.sleep(.1)
                os.write(fd, position)
            elif kind == "split-navigation":
                expected = b"git status"
                time.sleep(1.75)
                os.write(fd, b"gq")
                time.sleep(.15)
                os.write(fd, position[:4])
                time.sleep(.2)
                os.write(fd, position[4:] + expected)
            elif kind in ("split-command", "probe-deadline"):
                # The first '[' may be the start of either the shell command
                # or a cursor report. Only the next read disambiguates it.
                expected = b"[[ -d .git ]] && git status"
                if kind == "split-command":
                    time.sleep(.5)
                    os.write(fd, b"\x1b")
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, expected[:1])
                    read_until(lambda: raw.count(prompt) >= 2)
                else:
                    time.sleep(1.5)
                    os.write(fd, b"\x1b")
                    time.sleep(.35)
                    os.write(fd, expected[:1])
                    time.sleep(.3)
                os.write(fd, expected[1:])
            elif kind == "late-admission":
                # The first byte looks like a quit key. The rest can straddle
                # the mouse reset or arrive entirely in the shell.
                os.write(fd, position[:1])
                if gap is None:
                    read_until(lambda: raw.count(cursor) > queries)
                    os.write(fd, position[1:4])
                    read_until(lambda: raw.count(prompt) >= 2)
                    tail = position[4:]
                else:
                    time.sleep(gap)
                    tail = position[1:]
                expected = b"git status"
                os.write(fd, tail + expected)
            elif kind in ("silent-escape", "reply-in-command"):
                # Type while the reader holds Escape, during the mouse reset
                # or after the shell takes ownership. A cursor reply can
                # also split a command that starts like a terminal key.
                time.sleep(.5)
                if edit_before_reply:
                    os.write(fd, edit_before_reply)
                    if edit_before_reply == position:
                        read_until(lambda: b"Start typing your next command" in raw)
                    else:
                        time.sleep(.05)
                os.write(fd, b"\x1b")
                time.sleep(gap)
                if split_at:
                    os.write(fd, edit_after_reply[:split_at])
                    time.sleep(.05)
                os.write(fd, (position if kind == "reply-in-command" else b"") + edit_after_reply[split_at:])
                expected = edit_after_reply
            elif kind == "type":
                os.write(fd, b"git status ")
                read_until(lambda: raw.count(cursor) > queries)
                # The suffix belongs to the shell even if it shares the reply's write.
                os.write(fd, b"-s" + position + " café".encode())
                expected = "git status -s café".encode()
            elif kind in ("cancel-split-cursor", "cancel-abandoned-cursor", "cancel-shared-text", "cancel-shared-paste"):
                os.write(fd, b"cancelled draft")
                read_until(lambda: raw.count(cursor) > queries)
                cut = {"cancel-shared-text": 1, "cancel-shared-paste": 2}.get(kind, 4)
                os.write(fd, position[:cut])
                foreground = os.tcgetpgrp(fd)
                assert foreground != pid
                os.killpg(foreground, signal.SIGTERM)
                # Withhold the remaining frame bytes across the cancellation deadline.
                read_until(lambda: raw.count(prompt) >= 2)
                time.sleep(.75)  # Longer than the usual zsh key-sequence timeout.
                if kind == "cancel-shared-text":
                    expected = b"echo 1R and ;1R"
                    os.write(fd, expected)
                elif kind == "cancel-shared-paste":
                    expected = b"first line\nsecond line"
                    os.write(fd, paste_begin[cut:] + expected + paste_end + position)
                else:
                    expected = b"1echo 1R and ;1R"
                    os.write(fd, b"1")
                    time.sleep(.75)
                    # A matching digit belongs to the typed command if no R follows.
                    tail = b"R" + expected if kind == "cancel-split-cursor" else expected[1:]
                    os.write(fd, tail)
            elif kind == "first-paste":
                # Escape alone could also mean the user wants to quit.
                os.write(fd, paste_begin[:1])
                time.sleep(.4)
                expected = b"first line\nsecond line"
                os.write(fd, paste_begin[1:] + expected + paste_end)
                read_until(lambda: raw.count(cursor) >= queries + 2)
                os.write(fd, position * 2)
            elif kind == "paste":
                os.write(fd, b":")
                read_until(lambda: raw.count(cursor) > queries)
                expected = b":one\nsecond line\n"
                os.write(fd, paste_begin[:3])
                time.sleep(.4)  # Longer than the missing-reply idle fallback.
                os.write(fd, paste_begin[3:] + expected[1:] + paste_end + position)
            elif kind == "same-read-key":
                # Tea may not have seen any text when the reader frames
                # the partial Linux console F1 key in the same packet.
                os.write(fd, b"echo bad\x1b[[")
                read_until(lambda: raw.count(cursor) > queries)
                time.sleep(.3)
                os.write(fd, b"Apwd" + position)
                expected = b""
            elif kind == "split-rejected":
                os.write(fd, b"echo bad")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, edit_before_reply)
                time.sleep(gap or .3)
                os.write(fd, edit_after_reply + position)
                expected = expected_edit
            elif edit_before_reply is not None:
                os.write(fd, b"echo bad")
                read_until(lambda: raw.count(cursor) > queries)
                os.write(fd, edit_before_reply + position + edit_after_reply)
                expected = expected_edit
            else:
                os.write(fd, b"q")
                read_until(lambda: raw.count(cursor) > queries)
                if kind == "quit-then-type":
                    expected = b"git status --short"
                    # A slow reply is one terminal event. Keep both neighboring words.
                    os.write(fd, b"git status" + position[:3])
                    time.sleep(.4)
                    os.write(fd, position[3:] + b" --short")
                else:
                    expected = b""
                    os.write(fd, position)
            read_until(lambda: raw.count(prompt) >= 2)
            if not manual_reply:
                assert b"Help needs no API key or internet." in raw
            os.write(fd, b"\x1d")
            record = home / "recorded"
            read_until((home / "ready").exists)
            actual = record.read_bytes()
            first = next((i for i, pair in enumerate(zip(actual, expected)) if pair[0] != pair[1]),
                         min(len(actual), len(expected)))
            assert actual == expected, (f"{kind} gap={gap}: changed editable draft at byte {first}, "
                                        f"got {len(actual)} bytes, expected {len(expected)}, "
                                        f"queries={raw.count(cursor)}")
            assert (home / "submitted").read_text().splitlines() == ["openai"], f"{kind}: draft was submitted"
            if kind.startswith("cancel-shared-"):
                os.write(fd, b'bindkey -l > "$HOME/maps-after"; : > "$HOME/maps-ready"\r')
                read_until((home / "maps-ready").exists)
                assert (home / "maps-before").read_bytes() == (home / "maps-after").read_bytes()
            os.write(fd, b"exit 0\r")
            deadline = time.monotonic() + 5
            while time.monotonic() < deadline:
                ended, rc = os.waitpid(pid, os.WNOHANG)
                if ended:
                    pid = 0
                    assert os.waitstatus_to_exitcode(rc) == 0
                    break
                if select.select([fd], [], [], .05)[0]:
                    try:
                        os.read(fd, 65536)
                    except OSError as error:
                        if error.errno != errno.EIO:
                            raise
            else:
                raise AssertionError("the original shell did not exit")
        finally:
            os.close(fd)
            if pid:
                # Closing the PTY can make zsh exit before cleanup sends the signal.
                with suppress(ProcessLookupError):
                    os.kill(pid, signal.SIGKILL)
                os.waitpid(pid, 0)


if group == "draft":
    for case in ("type", "paste", "first-paste", "quit", "quit-then-type", "split-admission",
                 "cancel-split-cursor", "cancel-abandoned-cursor", "cancel-shared-text", "cancel-shared-paste"):
        check(case)
elif group == "handoff":
    check("silent-escape", gap=.12, edit_after_reply=b"q")
    check("silent-escape", gap=.7, edit_after_reply=b"q")
    for gap in (.35, .7):
        check("silent-escape", gap=gap, edit_after_reply=b"OPENAI_BASE_URL=example")
    for gap in (.35, .55, .7):
        check("silent-escape", gap=gap, edit_after_reply=b"git status")
    for gap in (.35, .55, .7):
        check("silent-escape", gap=gap, edit_after_reply=b"[[ -d .git ]] && git status")
    check("late-admission", gap=.9)
    check("late-admission")
elif group == "navigation":
    check("silent-escape", b"g", gap=.45, edit_after_reply=b"git status")
    check("split-command")
    check("probe-deadline")
    check("late-navigation")
    check("split-navigation")
    # Put the quit key on each side of expiry. Keep the plain command's
    # quit and suffix in one write, even on a descheduled test driver.
    check("expired-burst", b"j", gap=1.90, reply_delay=.15, edit_after_reply=b"q . response.json")
    check("expired-burst", b"jq . response.json", gap=2.05)
    # Cross the probe deadline with jq pending. Deliver the edit and its
    # suffix together so scheduler latency cannot separate those two events.
    # The Go test also puts End before expiry and the suffix 150 ms later.
    check("expired-burst", b"jq", gap=1.96, reply_delay=.08, edit_after_reply=b"\x1b[F . response.json")
    check("edit-after-rejection")
elif group == "editing":
    for command, cut in ((b"jq . response.json", 2), (b"GIT_TRACE=1 git status", 1), (b"g status", 2)):
        check("early-burst", command, expected_edit=command)
        check("early-burst", command[:cut], edit_after_reply=command[cut:], expected_edit=command)
    check("early-burst", b"gq")
    check("early-burst", b"jq . response.json", reply_delay=.4)
    check("early-burst", b"echo bad\x1b[99~pwd", gap=.5)
    check("early-burst", b"echo\x1b[F pwd")
    check("early-burst", b"echo\x1b[27u pwd")
    check("early-burst", b"jq\x1b[F . response.json")
    check("split-shortcut")
    check("split-shortcut", gap=.35)
    check("split-shortcut", b"\x1b", gap=.75)
    check("idle-shortcut")
    check("end-handoff")
    check("wheel-before-reply")
    check("expired-edit", reply_delay=.25)
    check("expired-edit", reply_delay=.15)
    check("held-escape")
    check("held-escape", gap=.27)
elif group == "edit-keys":
    check("same-read-key")
    for key in (b"OR", b"[1;2R", b"[1;5R", b"[99~", b"[[A", b"OZ"):
        check("split-rejected", b"\x1b", edit_after_reply=key + b"pwd")
    check("split-rejected", b"\x1b[[", edit_after_reply=b"Epwd")
    check("silent-escape", position, gap=.12, edit_after_reply=b"OFFLINE=1 echo hi")
    check("held-escape", b"OFFLINE=1", gap=.35)
    check("held-escape", b"OF", gap=.3, edit_after_reply=b"\x15pwd", expected_edit=b"pwd")
    check("reply-in-command", position, gap=.12, edit_after_reply=b"OFFLINE=1 echo hi", split_at=2)
    for cut in (0, 1, 2):
        check("silent-escape", position, gap=.35, edit_after_reply=b"OFFLINE=1 echo hi", split_at=cut)
    check("unconfirmed-key", b" . file\x1b", edit_after_reply=b"ORpwd")
    # zsh owns editing and its key bindings. Discard a draft if the pager consumed
    # an editing key. The same key after the terminal reply still reaches zsh.
    for name, key in {
        "kill-line": b"\x15",
        "kill-word": b"\x17",
        "cursor-left": b"\x1b[D",
        "end": b"\x1b[F",
        "alt-b": b"\x1bb",
        "modified-text": b"\x1b[98;3;98u",
        "backspace": b"\x7f",
        "unknown-key": b"\x1b[99~",
        "f3": b"\x1bOR",
    }.items():
        check(name, key + b"pwd")
    check("shell-kill-line", b"", edit_after_reply=b"\x15pwd", expected_edit=b"pwd")
elif group == "fragments":
    check("last-page")
    check("unconfirmed-key", b" . caf\xc3", edit_after_reply=b"\xa9.json")
    check("unconfirmed-key", b" . file\x1b", edit_after_reply=b"[97u.json")
    check("unconfirmed-key", b" . file\x1b[9", edit_after_reply=b"7u.json")
    check("unconfirmed-key", b" . file\x1b[<64;", edit_after_reply=b"1;1M.json")
    check("unconfirmed-key", position + b"\xc3", edit_after_reply=b"\xa9.json", expected_edit=b"jq\xc3\xa9.json")
    check("reply-escape")
    check("split-handoff-key", b"\x1b", edit_after_reply=b"[D")
    check("split-handoff-key", b"\x1b[", edit_after_reply=b"D")
    check("split-handoff-key", b"\x1b[1;", edit_after_reply=b"5D")
elif group == "framing":
    check("fallback-escape", b"g", gap=2.5)
    check("fallback-escape", b"\x1b[B", gap=.1)
    check("reject-before-text")
    for cut in (0, 1):
        check("unconfirmed-key", b" . file\x1b", edit_after_reply=b"ORpwd", gap=.9, split_at=cut)
    check("pending-arrow")
    check("split-navigation-key", b"OA", gap=.35)
    for key in (b"[B", b"[<64;1;1M", b"[5~", b"OA"):
        check("split-navigation-key", key)
        check("split-navigation-key", key, edit_after_reply=position)
    check("split-rejected", b"\x7f" + paste_begin[:1], gap=.9, edit_after_reply=paste_begin[1:] + b"pwd" + paste_end)
    check("split-rejected", b"\x7f" + paste_begin[:3], edit_after_reply=paste_begin[3:] + b"echo old" + paste_end)
    check("split-rejected", b"\x7f\xc3", edit_after_reply=b"\xa9cho old")
    check("split-rejected", b"\x1b", edit_after_reply=b"[Dpwd")
    check("split-rejected", b"\x1b", edit_after_reply=b"[3~hello")
    check("split-rejected", b"\x1b[<64;", edit_after_reply=b"55;9M", expected_edit=b"echo bad")
elif group == "rejection":
    check("unconfirmed-key", b" . file\x1b", edit_after_reply=b"ODpwd")
    check("wheel-before-reply", b"\x1b[<64;", edit_after_reply=b"1;1M")
    check("held-escape", b"OPENAI_BASE_URL=example", gap=.3)
    check("silent-escape", gap=.35, edit_after_reply=b"OFFLINE=1 echo hi")
    check("split-rejected", b"\x1b[F" + paste_begin + b"prefix\x1b[201;1~",
          edit_after_reply=b"cmd #\x1b]11;abc" + paste_end)
    check("malformed-osc", b"\x1b[F" + paste_begin + b"text\x1b]11;abc" + paste_end)
    check("early-unicode", b"\xc3", gap=.3)
    check("rejected-handoff")
    check("rejected-handoff", b" -r")
    check("rejected-paste")
    check("rejected-paste", gap=.3)
    check("rejected-paste", paste_begin[:3], gap=.3)
    check("rejected-paste", paste_begin[:3], gap=.3, edit_after_reply=paste_begin + b"new" + paste_end)
    check("navigation-escape")
    check("navigation-escape", position)
    check("shortcut-escape")
    check("scroll-navigation", b"\x1b[B")
    check("scroll-navigation", b" ")
    check("fallback-edit")

else:
    raise ValueError(f"unknown zsh test group {group}")
