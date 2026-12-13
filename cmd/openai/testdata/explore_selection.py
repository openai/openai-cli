"""Press a key in the standalone picker and report only the subsequent output."""
import os
from pathlib import Path
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "scripts"))
from image_picker_harness import ANSI, Terminal, screen

binary, query, key = sys.argv[1:]
args = ["-test.run=^TestMainDispatchProcess$", "--", "openai", "explore"]
terminal = Terminal(binary, args, os.environ, width=120, height=36, deadline=time.monotonic() + 12)
try:
    terminal.wait("Esc cancels")
    if query:
        terminal.send(query.encode())
        # The renderer can update the search field across several frames.
        while b"Search  " + query.encode() not in screen(terminal.raw, *terminal.initial_size):
            assert terminal.running(), terminal.text()
            terminal.read()
    else:
        terminal.wait("Workflows 1/10")
    start = len(terminal.raw)
    terminal.send(b"\r" if key == "enter" else b"\x1b")
    while terminal.running():
        terminal.read()
    terminal.drain_eof()
    assert terminal.child.returncode == (0 if key == "enter" else 130), terminal.text()
    # The last picker frame can arrive in partial UTF-8 chunks after Enter.
    # Only check help or cancellation after the picker restores the cursor.
    _, restored, output = terminal.raw[start:].rpartition(b"\x1b[?25h")
    assert restored, "the picker did not restore the cursor"
    print(ANSI.sub("", output.decode()))
finally:
    terminal.close()
