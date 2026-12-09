"""Exercise the real Explore guide and its final command in a private terminal."""
import os
from pathlib import Path
import pty
import select
import shlex
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "scripts"))
from image_picker_harness import ANSI, Terminal

binary, action = sys.argv[1:]
args = ["--project=proj_guide", "explore"]
args += ["--full-screen"] if action == "cancel" else ["--guide", "batches", "create"]
home = Path(os.environ["HOME"])
# Keep stdout interactive but separate from the guide on stderr.
master, slave = pty.openpty()
term = Terminal(binary, args, os.environ, width=240, height=36, cwd=home,
                output_file=slave, deadline=time.monotonic() + 20)
try:
    if action == "cancel":
        term.wait("Explore commands")
        start = len(term.raw)
        term.send(b"batches create")
        term.wait("F3", after=start)
        term.send(b"\x1bOR")  # F3 opens the selected command's guide.
    term.wait("Guided input")
    term.send(b"24h\r/v1/responses\rfile_guide")
    term.send(b"\x13")  # Ctrl+S must not run anything while editing.
    term.send(b"\x12\x13\r")  # Queued Ctrl+S and Enter must not confirm an unseen review.
    term.wait("Review command")
    term.wait("file_guide")
    term.wait("Ctrl+S run")
    start = len(term.raw)
    if action == "cancel":
        term.send(b"\x1b")
        term.wait("Guided input", after=start)
        term.send(b"\x03")
    elif action == "print":
        term.send(b"\r")
    else:
        (home / "confirmed").touch()
        term.send(b"\x13")  # Ctrl+S
    term.finish({"cancel": 130, "reject": 1}.get(action, 0), expect_alternate_screen=True)
    output = bytearray()
    while select.select([master], [], [], 0)[0]:
        output.extend(os.read(master, 65536))
    text = output.decode().strip()
    if action == "print":
        assert len(text.splitlines()) == 1, text
        words = shlex.split(text)
        assert words[0] == binary and "--project=proj_guide" in words, text
        assert words[-8:] == ["batches", "create", "--completion-window", "24h",
                              "--endpoint", "/v1/responses", "--input-file-id", "file_guide"], text
    elif action == "run":
        assert "batch_guide" in text, text
    else:
        assert not text, text
        if action == "reject":
            error = ANSI.sub("", term.raw[start:].decode())
            assert error.count("req_guide") == 1 and "HTTP 400" in error, error
finally:
    term.close()
    os.close(master)
    os.close(slave)
