"""Drive one terminal prompt in the compiled Go test's CLI subprocess."""
import errno
import json
import os
import pty
import signal
import sys

binary, answer, *args = sys.argv[1:]
pid, master = pty.fork()
if pid == 0:
    os.execv(binary, [binary, "-test.run=^TestMainDispatchProcess$", "--", "openai", *args])


def timeout(*_):
    raise TimeoutError("CLI did not finish the confirmation")


signal.signal(signal.SIGALRM, timeout)
signal.alarm(8)
output = bytearray()
try:
    while True:
        try:
            part = os.read(master, 4096)
        except OSError as exc:
            if exc.errno != errno.EIO:
                raise
            break
        if not part:
            break
        output.extend(part)
        if answer and b"[y/N] " in output:
            os.write(master, answer.encode())
            answer = ""
    _, status = os.waitpid(pid, 0)
    pid = 0
finally:
    signal.alarm(0)
    os.close(master)
    if pid:
        os.kill(pid, signal.SIGKILL)
        os.waitpid(pid, 0)
print(json.dumps({"exit": os.waitstatus_to_exitcode(status), "transcript": output.decode()}))
