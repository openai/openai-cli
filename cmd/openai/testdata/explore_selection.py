"""Press a key in the standalone picker and report only the subsequent output."""
import os
from pathlib import Path
import sys
import time

sys.path.insert(0, str(Path(__file__).resolve().parents[3] / "scripts"))
from image_picker_harness import ANSI, Terminal

binary, query, key = sys.argv[1:]
args = ["-test.run=^TestMainDispatchProcess$", "--", "openai", "explore"]
terminal = Terminal(binary, args, os.environ, width=120, height=36, deadline=time.monotonic() + 12)
try:
    terminal.wait("Esc cancels")
    query_start = len(terminal.raw)
    terminal.send(query.encode())
    terminal.wait(query, after=query_start)
    start = len(terminal.raw)
    terminal.send(b"\r" if key == "enter" else b"\x1b")
    while terminal.running():
        terminal.read()
    terminal.drain_eof()
    assert terminal.child.returncode == (0 if key == "enter" else 130), terminal.text()
    print(ANSI.sub("", terminal.raw[start:].decode()))
finally:
    terminal.close()
