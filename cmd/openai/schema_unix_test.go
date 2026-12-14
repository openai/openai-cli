//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Only the process that forked a child may wait for it or signal it. The
// simulation below supplies both operations without constructing a PTY.
const schemaPTYOwnership = `
import errno, os, re, signal, socket, time

class DirectChild:
    def __init__(self, pid, wait, deliver):
        if pid <= 0:
            raise ValueError("invalid direct child")
        self.pid, self.wait, self.deliver = pid, wait, deliver
        self.status = None
        self.delivery_failed = False

    def poll(self):
        if self.status is not None:
            return self.status
        if self.pid is None:
            raise RuntimeError("lost direct-child ownership")
        # Revoke before waitpid. Only an outstanding child restores authority.
        pid, self.pid = self.pid, None
        child, status = self.wait(pid, os.WNOHANG)
        if (child, status) == (0, 0):
            self.pid = pid
        elif child == pid and (os.WIFEXITED(status) or os.WIFSIGNALED(status)):
            self.status = status
        else:
            raise RuntimeError("unexpected direct-child wait result")
        return self.status

    def send(self, number, check=None):
        if self.poll() is not None or self.deliver is None:
            return False
        if check is not None:
            check()
        deliver, self.deliver = self.deliver, None
        self.delivery_failed = True
        deliver(self.pid, number)
        self.delivery_failed = False
        if number != signal.SIGKILL:
            self.deliver = deliver
        return True

def dispatch_offset(child, number, check, output):
    if not child.send(number, check):
        raise RuntimeError("CLI exited before the requested signal")
    return len(output)

def cursor_ordered(output, boundary):
    # Use raw capture offsets. Buffered bytes can arrive after dispatch
    # even when the application wrote them earlier.
    if boundary is None or not 0 < boundary < len(output):
        return False
    hidden_before = visible_after = False
    for transition in re.finditer(rb"\x1b\[\?25([hl])", output):
        if transition.end() <= boundary:
            hidden_before = transition.group(1) == b"l"
        elif transition.start() >= boundary:
            visible_after = transition.group(1) == b"h"
        else:
            # A split across the dispatch boundary is inconclusive.
            return False
    return hidden_before and visible_after

def check_deadline(deadline, now, stopped):
    if stopped:
        raise RuntimeError("PTY owner stopped")
    if now >= deadline:
        raise TimeoutError("PTY deadline expired")

def owner_check(expected_parent, get_parent, now, stopped):
    def running(limit):
        check_deadline(limit, now(), stopped() or get_parent() != expected_parent)
        # A stop or expiry can occur during the parent lookup. Sample locally
        # once more without another parent lookup or controller poll.
        check_deadline(limit, now(), stopped())
    return running

def read_primary(read, fd, size):
    # The supervisor still holds the replica. EOF and EIO are unexpected.
    try:
        data = read(fd, size)
    except OSError as error:
        if isinstance(error, BlockingIOError) and error.errno in (errno.EAGAIN, errno.EWOULDBLOCK):
            raise
        raise RuntimeError("PTY drain failed") from error
    if not data:
        raise RuntimeError("unexpected PTY EOF")
    return data

def finish_children(children, deadline, pause, now=time.monotonic):
    # Start both cleanups before waiting. A failed delivery leaves wait
    # authority only. A failed wait revokes even that child's signal target.
    errors = []
    for child in children:
        try:
            child.send(signal.SIGKILL, lambda: check_deadline(deadline, now(), False))
        except BaseException as error:
            errors.append(error)
    while True:
        pending = False
        for child in children:
            if child.pid is not None:
                try:
                    if child.poll() is None:
                        pending = True
                except BaseException as error:
                    errors.append(error)
        if not pending:
            break
        if now() >= deadline:
            raise TimeoutError("direct child was not reaped")
        try:
            pause()
        except BaseException as error:
            errors.append(error)
            # A broken drain must not prevent independent wait accounting.
            pause = lambda: time.sleep(.01)
    if errors:
        raise errors[0]

def control(channel, token, deadline, check, sending=False):
    # One byte per transition. Only the final explicit EOF is valid.
    while True:
        check(deadline)
        try:
            if sending:
                if channel.send(token) != 1:
                    raise RuntimeError("failed PTY handshake write")
            elif channel.recv(1) != token:
                raise RuntimeError("missing PTY handshake confirmation")
        except socket.timeout:
            if sending:
                raise TimeoutError("PTY handshake write timed out")
            continue
        check(deadline)
        return True

def require_cleanup(confirmed, status):
    if not confirmed or status != 0:
        raise RuntimeError("controller failed or confirmation missing")

class Interaction:
    # READY / ARM / ACK, FRAME / ACT, FINISH / DONE / EOF.
    # The controller never receives a CLI PID, PTY descriptor or signal choice.
    def __init__(self, channel, controller, check, readable):
        self.channel, self.controller = channel, controller
        self.check, self.readable = check, readable
        self.phase = "initial"
        self.boundary = None

    def live(self, deadline):
        self.check(deadline)
        if self.controller.poll() is not None or self.readable():
            raise RuntimeError("controller exited or sent unsolicited data")
        # A stop or deadline can arrive during either controller check.
        self.check(deadline)

    def begin(self, expected, phase):
        if self.phase != expected:
            raise RuntimeError("out-of-order PTY interaction")
        self.phase = phase

    def register(self, deadline):
        self.begin("initial", "registering")
        control(self.channel, b"R", deadline, self.check)
        self.live(deadline)
        control(self.channel, b"A", deadline, self.check, True)
        control(self.channel, b"K", deadline, self.check)
        self.live(deadline)
        self.phase = "armed"

    def release(self, deadline, cli, foreground, write):
        self.begin("armed", "gated")
        if not foreground or cli.poll() is not None:
            raise RuntimeError("missing live foreground child")
        self.live(deadline)
        # From here even an ambiguous write must be treated as a possible launch.
        self.phase = "releasing"
        if write(b"F") != 1:
            raise RuntimeError("could not release CLI gate")
        # The CLI can already run. Only a successful second check permits ACT.
        self.phase = "written"
        self.live(deadline)
        self.phase = "released"

    def action(self, deadline, service):
        self.begin("released", "requesting")
        self.live(deadline)
        control(self.channel, b"F", deadline, self.check, True)
        control(self.channel, b"I", deadline, service)
        self.live(deadline)
        self.phase = "acting"

    def dispatch(self, deadline, cli, number, output):
        if self.phase != "acting":
            raise RuntimeError("out-of-order PTY dispatch")
        try:
            self.boundary = dispatch_offset(cli, number, lambda: self.live(deadline), output)
        except BaseException:
            self.phase = "dispatch_failed"
            raise
        # Record the commitment before checking the controller again. Loss
        # after delivery must never permit replay or successful completion.
        self.phase = "dispatched"
        self.live(deadline)
        self.phase = "observing"
        return self.boundary

    def complete(self, deadline, cli, pause):
        self.begin("observing", "finishing")
        if cli.status is None:
            raise RuntimeError("missing CLI reap")
        self.live(deadline)
        control(self.channel, b"X", deadline, self.check, True)
        confirmed = control(self.channel, b"D", deadline, self.check)
        control(self.channel, b"", deadline, self.check)
        while self.controller.poll() is None:
            self.check(deadline)
            pause()
        self.check(deadline)
        require_cleanup(confirmed, self.controller.status)
        self.phase = "done"

class Descriptors:
    def __init__(self):
        self.owned, self.failed = {}, False

    def keep(self, name, close, *args):
        self.owned[name] = (close, args)

    def close(self, name):
        # Never retry a numeric descriptor after an ambiguous close.
        close, args = self.owned.pop(name)
        try:
            close(*args)
        except BaseException:
            self.failed = True
            raise

    def finish(self, names, errors):
        for name in names:
            if name in self.owned:
                try:
                    self.close(name)
                except BaseException as error:
                    errors.append(error)

class LatePTYOutput(RuntimeError):
    pass

def finish_terminal(descriptors, master, nonblocking, deadline, errors, read, now=time.monotonic):
    # Keep both ends until the last read attempt, even after both waits.
    # Would-block describes this instant only. It cannot prove delivery.
    state = "not_opened"
    try:
        if master is not None:
            state = "incomplete"
            if not nonblocking:
                raise RuntimeError("nonblocking PTY reads unavailable")
            while True:
                check_deadline(deadline, now(), False)
                try:
                    read_primary(read, master, 65536)
                except BlockingIOError:
                    check_deadline(deadline, now(), False)
                    state = "would_block"
                    break
                # Reject late output once, then discard remaining chunks.
                if not errors:
                    errors.append(LatePTYOutput("late PTY output after the restoration snapshot"))
    except BaseException as error:
        errors.append(error)
    finally:
        descriptors.finish(("slave", "master"), errors)
    return state

def direct_evidence(cli, controller, interaction, foreground, drained, descriptors, errors):
    children = [child for child in (cli, controller) if child is not None]
    cli_reaped = cli is not None and cli.status is not None
    controller_reaped = controller is not None and controller.status is not None
    completed = interaction is not None and interaction.phase == "done"
    closed = not descriptors.failed and not descriptors.owned
    lost = any(child.pid is None and child.status is None for child in children)
    failed = any(child.delivery_failed for child in children)
    expired = any(isinstance(error, TimeoutError) for error in errors)
    confirmed = (cli_reaped and controller_reaped and controller.status == 0 and completed
                 and foreground and drained and closed and not lost and not failed and not errors)
    return {"cli_reaped": cli_reaped, "controller_reaped": controller_reaped,
            "controller_completed": completed, "foreground_verified": foreground,
            "drain_would_block": drained, "descriptors_closed": closed,
            "ownership_lost": lost, "delivery_failed": failed,
            "deadline_exceeded": expired, "cleanup_uncertain": not confirmed}

def supervisor_result(observation, evidence, cli, controller, interaction, final_drain, errors, output, boundary):
    lifecycle = {"direct_children": evidence, "worker_containment": "unverified"}
    if not evidence["cleanup_uncertain"] and not errors:
        return 0, {**observation, **lifecycle, "cursor_ordered": cursor_ordered(output, boundary)}
    # Build failure output independently. Exception text can include captured data.
    return 1, {**lifecycle, "phase": interaction.phase if interaction is not None else "initial",
               "final_drain": final_drain, "failures": [type(error).__name__ for error in errors],
               "child_exits": {
                   name: os.waitstatus_to_exitcode(child.status) if child is not None and child.status is not None else None
                   for name, child in (("cli", cli), ("controller", controller))}}
`

// Only the schema supervisor owns the session, PTY and both direct children.
// Deadlines govern polling decisions. The two waits cannot bound kernel
// termination or account for detached workers.
const schemaDirectChildPTY = schemaPTYOwnership + `
import contextlib, fcntl, io, json, pty, select, struct, sys, termios
expected_parent = int(sys.argv.pop(3))
supervisor = os.getpid()
stopping = False

def stop(number, frame):
    global stopping
    stopping = True

running = owner_check(expected_parent, os.getppid, time.monotonic, lambda: stopping)
supervisor_alive = owner_check(supervisor, os.getppid, time.monotonic, lambda: stopping)

def fork_child(limit):
    # Restore normal wait semantics before either fork. No other reaper runs.
    signal.signal(signal.SIGCHLD, signal.SIG_DFL)
    running(limit)
    return os.fork()

def pause():
    time.sleep(.01)

def run_controller():
    # Forked before PTY or gate creation. Never retain the Go result pipe.
    channel.close()
    for fd in (0, 1, 2):
        os.close(fd)
    for token, sending in ((b"R", True), (b"A", False), (b"K", True)):
        control(peer, token, launch, supervisor_alive, sending)
    for token, sending in ((b"F", False), (b"I", True), (b"X", False), (b"D", True)):
        control(peer, token, deadline, supervisor_alive, sending)
    peer.close()

def run_cli():
    channel.close()
    os.close(master)
    os.close(gate_write)
    for fd in (0, 1, 2):
        os.dup2(slave, fd)
    os.close(slave)
    for number in (signal.SIGINT, signal.SIGTERM, signal.SIGTTOU, signal.SIGHUP):
        signal.signal(number, signal.SIG_DFL)
    ready, _, _ = select.select([gate_read], [], [], max(0, launch - time.monotonic()))
    if not ready or os.read(gate_read, 1) != b"F":
        return
    os.close(gate_read)
    supervisor_alive(launch)
    os.execve(argv[0], argv, os.environ)

# Only the observation fragments see this adapter. Keep the shared report's
# broad OSError handler from accepting anything except a nonblocking empty read.
class ObservationIO:
    write = staticmethod(os.write)
    set_blocking = staticmethod(os.set_blocking)
    getpid = staticmethod(os.getpid)
    waitstatus_to_exitcode = staticmethod(os.waitstatus_to_exitcode)

    @staticmethod
    def read(fd, size):
        return read_primary(os.read, fd, size)

def pump():
    # One chunk per turn, including while the controller response is pending.
    try:
        data = read_primary(os.read, master, 65536)
    except BlockingIOError:
        return False
    output.extend(data)
    return True

def service(limit):
    running(limit)
    pump()

def drain_pause():
    if not nonblocking:
        pause()
    elif select.select([master], [], [], .01)[0]:
        pump()

def observe(os):
    phases, sent = [], False
    boundary = None
    filled, stop_drain, saved_before_signal = 0, False, None
    started = time.monotonic()
    observation = min(deadline, started + 2.5)
    while time.monotonic() < observation:
        interaction.live(deadline)
` + terminalCleanupFrame + `
        if not sent:
            if hidden and frame:
                interaction.action(observation, service)
                number = signal.SIGTERM if mode == "result_terminate_wait" else signal.SIGINT
                interaction.live(observation)
` + terminalCleanupEscape + `
                boundary = interaction.dispatch(observation, cli, number, output)
                phases.append(["signal_sent", int(number), time.monotonic() - started])
                sent = True
        if cli.poll() is not None:
            break
    exceeded = cli.status is None
    if exceeded:
        phases.append(["watchdog", time.monotonic() - started])
        try:
            finish_children([cli], min(deadline, time.monotonic() + 2), drain_pause)
        except BaseException as error:
            errors.append(error)
        raise TimeoutError("CLI observation watchdog expired")
    status = cli.status
    interaction.live(observation)
    drain_limit = min(deadline, time.monotonic() + .5)
` + terminalCleanupAttributes + `
        interaction.live(drain_limit)
` + terminalCleanupDrainAndReport + `
    interaction.live(drain_limit)
    return boundary

for number in (signal.SIGINT, signal.SIGTERM):
    signal.signal(number, stop)
started = time.monotonic()
launch, deadline = started + 1.5, started + 8
descriptors, errors = Descriptors(), []
controller = cli = interaction = master = None
foreground = nonblocking = False
output, report = bytearray(), {}
boundary = None
try:
    mode, argv = sys.argv[1], sys.argv[3:]
    if mode not in ("result_interrupt_wait", "result_terminate_wait") or not __debug__:
        raise RuntimeError("unsupported schema PTY mode")
    frame_text = os.environ.pop("OPENAI_CLI_TEST_PTY_FRAME").encode()
    pending_escape = os.environ.pop("OPENAI_CLI_TEST_PTY_ESCAPE", "") == "1"
    os.setsid()
    signal.signal(signal.SIGTTOU, signal.SIG_IGN)
    signal.signal(signal.SIGHUP, signal.SIG_IGN)

    channel, peer = socket.socketpair()
    descriptors.keep("channel", channel.close)
    descriptors.keep("peer", peer.close)
    channel.settimeout(.01)
    peer.settimeout(.01)
    controller_pid = fork_child(launch)
    if controller_pid == 0:
        code = 125
        try:
            run_controller()
            code = 0
        finally:
            os._exit(code)
    controller = DirectChild(controller_pid, os.waitpid, os.kill)
    descriptors.close("peer")
    interaction = Interaction(channel, controller, running, lambda: select.select([channel], [], [], 0)[0])
    interaction.register(launch)

    master, slave = pty.openpty()
    descriptors.keep("master", os.close, master)
    descriptors.keep("slave", os.close, slave)
    os.set_blocking(master, False)
    nonblocking = True
    fcntl.ioctl(slave, termios.TIOCSCTTY, 0)
    fcntl.ioctl(slave, termios.TIOCSWINSZ, struct.pack("HHHH", 30, 100, 0, 0))
    before = termios.tcgetattr(slave)
    gate_read, gate_write = os.pipe()
    descriptors.keep("gate_read", os.close, gate_read)
    descriptors.keep("gate_write", os.close, gate_write)
    interaction.live(launch)
    pid = fork_child(launch)
    if pid == 0:
        try:
            run_cli()
        finally:
            os._exit(125)
    cli = DirectChild(pid, os.waitpid, os.kill)
    descriptors.close("gate_read")
    if cli.poll() is not None or os.getsid(pid) != supervisor or os.getpgid(pid) != supervisor:
        raise RuntimeError("CLI did not inherit the supervisor session and group")
    interaction.live(launch)
    if cli.poll() is not None:
        raise RuntimeError("CLI exited before foreground setup")
    os.setpgid(pid, pid)
    os.tcsetpgrp(slave, pid)
    foreground = os.getsid(pid) == supervisor and os.getpgid(pid) == pid and os.tcgetpgrp(slave) == pid
    interaction.release(launch, cli, foreground, lambda token: os.write(gate_write, token))
    descriptors.close("gate_write")

    # Hold the observation privately until both waits and all closes finish.
    with contextlib.redirect_stdout(io.StringIO()) as captured:
        boundary = observe(ObservationIO)
    report = json.loads(captured.getvalue())
    report["supervisor_pid"] = report.pop("controller_pid")
    report["controller_pid"] = controller_pid
    interaction.complete(min(deadline, time.monotonic() + .5), cli, pause)
    running(deadline)
except BaseException as error:
    errors.append(error)
finally:
    # Cancel any unreleased gate first. A failed peer cannot strand the CLI
    # behind a separate wait. Retain both PTY ends through the reap attempts.
    descriptors.finish(("gate_write", "gate_read", "peer", "channel"), errors)
    try:
        children = [child for child in (cli, controller) if child is not None]
        finish_children(children, time.monotonic() + .5, drain_pause)
    except BaseException as error:
        errors.append(error)
    finally:
        final_drain = finish_terminal(descriptors, master, nonblocking,
                                      min(deadline, time.monotonic() + .5), errors, os.read)

try:
    running(deadline)
except BaseException as error:
    errors.append(error)
evidence = direct_evidence(cli, controller, interaction, foreground, final_drain == "would_block", descriptors, errors)
code, result = supervisor_result(report, evidence, cli, controller, interaction, final_drain, errors,
                                 output, boundary)
print(json.dumps(result))
sys.exit(code)
`

func TestSchemaPTYDirectChildOwnership(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the simulated PTY ownership cases")
	}
	// Include only the ownership policy. No fixture startup, OS wait or
	// signal function is available through the injected operations.
	const cases = `
if not __debug__:
    raise RuntimeError("ownership assertions disabled")
import json
pid = 1 << 64
outstanding, exited = (0, 0), (pid, 0)

def simulated(*events, fail_delivery=False):
    results, deliveries = iter(events), []
    def wait(target, options):
        assert target == pid and options == os.WNOHANG
        event = next(results)
        if isinstance(event, BaseException):
            raise event
        return event
    def deliver(target, number):
        assert target == pid
        deliveries.append(number)
        if fail_delivery:
            raise ProcessLookupError()
    return DirectChild(pid, wait, deliver), deliveries

def expect_error(kind, operation):
    try:
        operation()
    except kind:
        return
    raise AssertionError("expected " + kind.__name__)

def finish(*children):
    ticks = iter([0, 0, 1])
    finish_children(children, 1, None, lambda: next(ticks))

hide, show = b"\x1b[?25l", b"\x1b[?25h"
for before, after, expected in [
        (hide, show, True),
        (hide + show, b"text", False),
        (hide + show, show, False),
        (b"text", hide + show, False),
        (hide + show + hide, show + hide + show, True),
        (hide + hide, show + show, True),
        (hide, show + hide, False),
        (hide, b"", False),
        (hide, b"text", False),
        (hide, show[:-1], False)]:
    assert cursor_ordered(before + after, len(before)) == expected, (before, after)

# Reads may split either transition on its own side of dispatch.
child, sent = simulated(outstanding)
capture = bytearray(b"\xff" + hide[:2])
capture.extend(hide[2:])
boundary = dispatch_offset(child, signal.SIGTERM, None, capture)
capture.extend(show[:4])
capture.extend(show[4:])
assert sent == [signal.SIGTERM] and boundary == 1 + len(hide)
assert cursor_ordered(capture, boundary)

# Raw byte counts distinguish sampling before delivery (7), decoding (8),
# sampling after delivery (9) and re-encoding replacement characters (11).
def deliver_and_capture(target, number):
    assert target == pid and number == signal.SIGTERM
    sent.append(number)
    capture.extend(hide[4:])

child, sent = simulated(outstanding)
child.deliver = deliver_and_capture
capture = bytearray(b"\xff\xc3\xa9" + hide[:4])
assert len(capture) == 7
boundary = dispatch_offset(child, signal.SIGTERM, None, capture)
assert sent == [signal.SIGTERM] and boundary == 9
capture.extend(show)
assert cursor_ordered(capture, boundary)

# Reject every straddling transition, even with a separate hide and show.
for token in (hide, show):
    for split in range(1, len(token)):
        assert not cursor_ordered(hide + token + show, len(hide) + split)

def no_dispatch(child, kind, output=hide):
    boundary = None
    try:
        boundary = dispatch_offset(child, signal.SIGTERM, None, output)
    except kind:
        pass
    else:
        raise AssertionError("unexpected dispatch confirmation")
    assert boundary is None and not cursor_ordered(output + show, boundary)

child, sent = simulated(exited)
no_dispatch(child, RuntimeError)
assert not sent
child, sent = simulated(outstanding, fail_delivery=True)
no_dispatch(child, ProcessLookupError)
assert sent == [signal.SIGTERM] and child.delivery_failed

child, sent = simulated(outstanding)
capture = bytearray(b"\xff\xc3\xa9" + hide[:4])
def interrupted_delivery(target, number):
    deliver_and_capture(target, number)
    raise KeyboardInterrupt()
child.deliver = interrupted_delivery
no_dispatch(child, KeyboardInterrupt, capture)
assert len(capture) == 9
assert sent == [signal.SIGTERM] and child.delivery_failed and child.deliver is None

child, sent = simulated(outstanding, exited)
assert child.send(signal.SIGINT)
assert child.poll() == 0
assert not child.send(signal.SIGTERM)
assert sent == [signal.SIGINT]

child, sent = simulated(exited)
assert not child.send(signal.SIGKILL) and not sent
child, sent = simulated(outstanding, exited)
finish(child)
finish(child)
assert sent == [signal.SIGKILL]

class InterruptedResult:
    def __iter__(self):
        yield pid
        raise KeyboardInterrupt()

for result, error in [(ChildProcessError(), ChildProcessError), (OSError(), OSError),
                      ((pid + 1, 0), RuntimeError), (InterruptedResult(), KeyboardInterrupt)]:
    child, sent = simulated(result)
    expect_error(error, lambda: child.send(signal.SIGTERM))
    expect_error(RuntimeError, lambda: finish(child))
    assert not sent

child, sent = simulated(outstanding, outstanding, exited, fail_delivery=True)
expect_error(ProcessLookupError, lambda: child.send(signal.SIGINT))
finish(child)
assert sent == [signal.SIGINT] and child.status == 0
assert child.delivery_failed
require_cleanup(True, 0)
for confirmation, status in [(False, 0), (False, None), (True, 9)]:
    expect_error(RuntimeError, lambda: require_cleanup(confirmation, status))

class Stalled:
    def recv(self, size):
        raise socket.timeout()
    def send(self, data):
        raise socket.timeout()

for token, sending in [(b"P", False), (b"F", True), (b"F", False)]:
    ticks = iter([0, 1])
    def check(deadline):
        check_deadline(deadline, next(ticks), False)
    expect_error(TimeoutError, lambda: control(Stalled(), token, 1, check, sending))
expect_error(RuntimeError, lambda: check_deadline(1, 0, True))

# A separate synthetic direct child supplies the controller's wait evidence.
class Wire:
    def __init__(self, *replies, exit_status=0):
        self.replies, self.exit_status = iter(replies), exit_status
        self.sent, self.deliveries, self.gate = [], [], []
        self.status, self.stopped, self.readable = None, False, False
        self.now = 0
        self.child = DirectChild(pid + 1, self.wait, self.deliver)
        self.link = Interaction(self, self.child, self.check, lambda: self.readable)

    def wait(self, target, options):
        assert target == pid + 1 and options == os.WNOHANG
        return outstanding if self.status is None else (target, self.status)

    def deliver(self, target, number):
        assert target == pid + 1 and self.status is None
        self.deliveries.append(number)
        self.status = int(number)

    def check(self, limit):
        check_deadline(limit, self.now, self.stopped)

    def send(self, token):
        self.sent.append(token)
        return 1

    def recv(self, size):
        assert size == 1
        token = next(self.replies)
        if token == b"":
            self.status = self.exit_status
        return token

    def write(self, token):
        self.gate.append(token)
        return 1

for replies in [(b"",), (b"R", b""), (b"R", b"R"), (b"I",)]:
    wire = Wire(*replies)
    expect_error(RuntimeError, lambda: wire.link.register(1))
    assert not wire.gate and wire.link.phase == "registering"

for loss in ("exit", "unsolicited", "parent", "expired", "foreground", "write"):
    wire = Wire(b"R", b"K")
    wire.link.register(1)
    polls = 1 if loss == "foreground" else 2
    cli, sent = simulated(*([outstanding] * polls), exited)
    if loss == "exit":
        wire.status = 0
    wire.readable, wire.stopped = loss == "unsolicited", loss == "parent"
    def release():
        wire.link.release(0 if loss == "expired" else 1, cli, loss != "foreground",
                          (lambda token: 0) if loss == "write" else wire.write)
    expect_error(TimeoutError if loss == "expired" else RuntimeError, release)
    expect_error(RuntimeError, release)
    assert not wire.gate
    finish(cli, wire.child)
    assert cli.status == 0 and sent == [signal.SIGKILL]
    if loss == "exit":
        assert not wire.deliveries

# Change the owner's state inside the final readiness check. A post-write
# error alone would still let the CLI start or receive the requested signal.
for step in ("gate", "dispatch"):
    for reason, kind in (("stop", RuntimeError), ("deadline", TimeoutError)):
        wire = Wire(b"R", b"K", b"I")
        wire.link.register(1)
        polls = 2 if step == "gate" else 3
        cli, sent = simulated(*([outstanding] * polls), exited)
        if step == "dispatch":
            wire.link.release(1, cli, True, wire.write)
            wire.link.action(1, wire.check)

        def interrupted_readiness():
            if reason == "stop":
                wire.stopped = True
            else:
                wire.now = 1
            return False
        wire.link.readable = interrupted_readiness
        if step == "gate":
            expect_error(kind, lambda: wire.link.release(1, cli, True, wire.write))
            assert not wire.gate
        else:
            expect_error(kind, lambda: wire.link.dispatch(1, cli, signal.SIGINT, hide))
            assert wire.link.phase == "dispatch_failed" and wire.link.boundary is None
            assert wire.gate == [b"F"]
        assert not sent
        finish(cli, wire.child)
        assert sent == [signal.SIGKILL] and cli.status == 0 and wire.child.status is not None

    # Inject during the second owner check in live(), after readiness.
    # Isolate the pre-delivery check here. The full dispatch below also
    # validates controller liveness after the byte offset is recorded.
    for reason, kind in (("stop", RuntimeError), ("deadline", TimeoutError),
                         ("parent", RuntimeError), ("stable", None)):
        wire = Wire(b"R", b"K", b"I")
        wire.link.register(1)
        polls = 2 if step == "gate" else 3
        cli, sent = simulated(*([outstanding] * polls), exited)
        if step == "dispatch":
            wire.link.release(1, cli, True, wire.write)
            wire.link.action(1, wire.check)

        samples, events = [], []
        poll_controller, inspect_readiness = wire.child.poll, wire.link.readable
        def poll():
            status = poll_controller()
            events.append("poll")
            return status
        def readable():
            ready = inspect_readiness()
            events.append("readable")
            return ready
        def write_gate(token):
            written = wire.write(token)
            assert written == 1
            events.append("gate_write")
            return written
        def parent():
            events.append("parent")
            samples.append(wire.link.phase)
            if len(samples) == 2:
                if reason == "stop":
                    wire.stopped = True
                elif reason == "deadline":
                    wire.now = 1
                elif reason == "parent":
                    return pid + 3
            return pid + 2

        wire.child.poll, wire.link.readable = poll, readable
        wire.link.check = owner_check(pid + 2, parent, lambda: wire.now, lambda: wire.stopped)
        def perform():
            if step == "gate":
                return wire.link.release(1, cli, True, write_gate)
            return dispatch_offset(cli, signal.SIGINT, lambda: wire.link.live(1), hide)

        if kind is None:
            assert perform() == (None if step == "gate" else len(hide))
        else:
            expect_error(kind, perform)
        assert samples[1] == ("gated" if step == "gate" else "acting")
        order = ["parent", "poll", "readable", "parent"]
        if step == "gate" and kind is None:
            order = order + ["gate_write"] + order
        assert events == order, (step, reason, events)
        assert wire.gate == ([] if step == "gate" and kind is not None else [b"F"])
        requested = [signal.SIGINT] if step == "dispatch" and kind is None else []
        assert sent == requested
        wire.child.poll, wire.link.readable = poll_controller, inspect_readiness
        finish(cli, wire.child)
        assert sent == requested + [signal.SIGKILL] and cli.status == 0
        assert wire.deliveries == [signal.SIGKILL] and wire.child.status is not None

# A confirmed write followed by failed revalidation is irreversible. Even
# if a later check would pass, neither another release nor ACT is valid.
for reason in ("stop", "deadline", "controller"):
    wire = Wire(b"R", b"K", b"I")
    wire.link.register(1)
    cli, sent = simulated(outstanding, outstanding, exited)
    def write_then_lose_owner(token):
        assert wire.link.phase == "releasing"
        count = wire.write(token)
        if reason == "stop":
            wire.stopped = True
        elif reason == "deadline":
            wire.now = 1
        else:
            wire.status = 9
        return count
    expect_error(TimeoutError if reason == "deadline" else RuntimeError,
                 lambda: wire.link.release(1, cli, True, write_then_lose_owner))
    assert wire.link.phase == "written" and not sent
    wire.stopped = False
    expect_error(RuntimeError, lambda: wire.link.release(2, cli, True, wire.write))
    expect_error(RuntimeError, lambda: wire.link.action(2, wire.check))
    assert wire.gate == [b"F"] and wire.sent == [b"A"]
    finish(cli, wire.child)
    finish(cli, wire.child)
    assert sent == [signal.SIGKILL] and cli.status == 0
    assert wire.deliveries == ([] if reason == "controller" else [signal.SIGKILL])
    assert wire.child.status is not None

# An ambiguous gate write cannot authorize another release.
wire = Wire(b"R", b"K")
wire.link.register(1)
cli, sent = simulated(outstanding, outstanding, exited)
def uncertain_write(token):
    wire.write(token)
    raise OSError()
expect_error(OSError, lambda: wire.link.release(1, cli, True, uncertain_write))
expect_error(RuntimeError, lambda: wire.link.release(1, cli, True, wire.write))
finish(cli, wire.child)
assert wire.gate == [b"F"] and sent == [signal.SIGKILL] and cli.status == 0

wire = Wire(b"R", b"K", b"")
wire.link.register(1)
cli, sent = simulated(outstanding, outstanding, exited)
wire.link.release(1, cli, True, wire.write)
expect_error(RuntimeError, lambda: wire.link.action(1, wire.check))
finish(cli, wire.child)
finish(cli, wire.child)
assert wire.gate == [b"F"] and sent == [signal.SIGKILL] and not wire.deliveries
assert cli.status == 0 and wire.child.status == 0

# Loss between ACT and dispatch must suppress the requested stimulus.
wire = Wire(b"R", b"K", b"I")
wire.link.register(1)
cli, sent = simulated(outstanding, outstanding, outstanding, exited)
wire.link.release(1, cli, True, wire.write)
wire.link.action(1, wire.check)
wire.status = 9
expect_error(RuntimeError, lambda: wire.link.dispatch(1, cli, signal.SIGINT, hide))
assert wire.link.boundary is None and wire.link.phase == "dispatch_failed"
finish(cli, wire.child)
assert sent == [signal.SIGKILL] and not wire.deliveries and cli.status == 0

# A successful dispatch remains recorded if the owner stops or the
# controller exits during delivery. Cleanup still owns both wait results.
for reason in ("stop", "deadline", "controller"):
    wire = Wire(b"R", b"K", b"I")
    wire.link.register(1)
    cli, sent = simulated(outstanding, outstanding, outstanding, exited)
    wire.link.release(1, cli, True, wire.write)
    wire.link.action(1, wire.check)
    deliver = cli.deliver
    def deliver_then_lose_owner(target, number):
        deliver(target, number)
        if number == signal.SIGINT:
            if reason == "stop":
                wire.stopped = True
            elif reason == "deadline":
                wire.now = 1
            else:
                wire.status = 9
    cli.deliver = deliver_then_lose_owner
    expect_error(TimeoutError if reason == "deadline" else RuntimeError,
                 lambda: wire.link.dispatch(1, cli, signal.SIGINT, hide))
    assert wire.link.boundary == len(hide) and sent == [signal.SIGINT] and not cli.delivery_failed
    assert wire.link.phase == "dispatched"
    wire.stopped = False
    expect_error(RuntimeError, lambda: wire.link.dispatch(2, cli, signal.SIGINT, hide))
    finish(cli, wire.child)
    finish(cli, wire.child)
    expect_error(RuntimeError, lambda: wire.link.complete(2, cli, None))
    assert sent == [signal.SIGINT, signal.SIGKILL] and cli.status == 0
    assert wire.deliveries == ([] if reason == "controller" else [signal.SIGKILL])
    assert wire.child.status is not None and wire.link.phase == "dispatched"

def evidence(drained=True, descriptors=None, errors=()):
    return direct_evidence(cli, wire.child, wire.link, True, drained, descriptors or Descriptors(), errors)

observation = {"output": "private frame", "phases": [["signal_sent"]], "code": 0,
               "sent": True, "exceeded": False, "cursor_hidden": True,
               "cursor_visible": True, "modes_restored": True}
for tail, status, ok in [((b"",), 0, False), ((b"D", b"D"), 0, False),
                         ((b"D", b""), 9, False), ((b"D", b""), 0, True)]:
    wire = Wire(b"R", b"K", b"I", *tail, exit_status=status)
    cli, sent = simulated(outstanding, outstanding, exited)
    wire.link.register(1)
    wire.link.release(1, cli, True, wire.write)
    wire.link.action(1, wire.check)
    assert wire.link.dispatch(1, cli, signal.SIGINT, hide) == len(hide)
    assert wire.link.phase == "observing" and cli.poll() == 0
    def complete():
        wire.link.complete(1, cli, None)
    if ok:
        complete()
    else:
        expect_error(RuntimeError, complete)
    finish(cli, wire.child)
    assert wire.sent == [b"A", b"F", b"X"] and sent == [signal.SIGINT]
    assert evidence()["cleanup_uncertain"] == (not ok)
    assert evidence(False)["cleanup_uncertain"]
    assert evidence(errors=[TimeoutError()])["deadline_exceeded"]
    assert evidence(errors=[RuntimeError()])["cleanup_uncertain"]
    code, result = supervisor_result(observation, evidence(), cli, wire.child, wire.link, "would_block", [],
                                     hide + show, len(hide))
    if ok:
        assert code == 0 and all(result[key] == value for key, value in observation.items())
        assert result["cursor_ordered"] is True
        # A successful cleanup does not imply the cursor was restored.
        code, unordered = supervisor_result(observation, evidence(), cli, wire.child, wire.link,
                                             "would_block", [], hide + show, None)
        assert code == 0 and unordered["cursor_ordered"] is False
        ordered = result
    else:
        assert code == 1 and observation.keys().isdisjoint(result) and "cursor_ordered" not in result

# The last transition above completed both waits. Inject only reads, clocks
# and closes here. Every attempted read must precede both endpoint closes.
def simulate_drain(events, ticks, errors, nonblocking=True):
    fds, log, master = Descriptors(), [], object()
    fds.keep("master", log.append, "master")
    fds.keep("slave", log.append, "slave")
    reads, clock = iter(events), iter(ticks)
    def read(fd, size):
        assert fd is master and size == 65536
        log.append("read")
        event = next(reads)
        if isinstance(event, BaseException):
            raise event
        return event
    state = finish_terminal(fds, master, nonblocking, 1, errors, read, lambda: next(clock))
    assert log == ["read"] * len(events) + ["slave", "master"]
    assert not fds.owned and not fds.failed
    return state

def would_block():
    return BlockingIOError(errno.EAGAIN, "empty")

errors = []
assert simulate_drain([would_block()], [0, 0], errors) == "would_block" and not errors
original = ValueError("private frame")
errors = [original]
state = simulate_drain([b"one", b"two", would_block()], [0, 0, 0, 0], errors)
assert state == "would_block" and errors == [original]
code, failure = supervisor_result(observation, evidence(errors=errors), cli, wire.child, wire.link,
                                  state, errors, hide + show, len(hide))
assert code == 1 and failure == {
    "direct_children": evidence(errors=errors), "worker_containment": "unverified",
    "phase": "done", "final_drain": "would_block", "failures": ["ValueError"],
    "child_exits": {"cli": 0, "controller": 0}}
assert failure["direct_children"]["cleanup_uncertain"]

errors = []
assert simulate_drain([b"late", b"more", would_block()], [0, 0, 0, 0], errors) == "would_block"
assert len(errors) == 1 and isinstance(errors[0], LatePTYOutput)
assert evidence(errors=errors)["cleanup_uncertain"]

for events, ticks, nonblocking, kind in [
        ([b"busy", b"busy"], [0, 0, 1], True, TimeoutError),
        ([would_block()], [0, 1], True, TimeoutError),
        ([], [1], True, TimeoutError),
        ([], [], False, RuntimeError),
        ([b""], [0], True, RuntimeError),
        ([OSError(errno.EIO, "read")], [0], True, RuntimeError)]:
    errors = [original]
    state = simulate_drain(events, ticks, errors, nonblocking)
    assert state == "incomplete" and len(errors) == 2 and errors[0] is original
    assert isinstance(errors[1], kind)
    facts = evidence(False, errors=errors)
    code, failure = supervisor_result(observation, facts, cli, wire.child, wire.link, state, errors,
                                      hide + show, len(hide))
    assert code == 1 and failure["final_drain"] == "incomplete"
    assert "cursor_ordered" not in failure and observation.keys().isdisjoint(failure)
    assert failure["failures"] == ["ValueError", kind.__name__]
    assert facts["cleanup_uncertain"] and not facts["drain_would_block"]
    assert facts["deadline_exceeded"] == (kind == TimeoutError)

closed, errors = [], []
def broken_close(name):
    closed.append(name)
    raise OSError()
fds = Descriptors()
fds.keep("slave", broken_close, "slave")
fds.keep("master", closed.append, "master")
fds.finish(("slave", "master"), errors)
fds.finish(("slave", "master"), errors)
assert closed == ["slave", "master"] and len(errors) == 1
assert not evidence(descriptors=fds)["descriptors_closed"]
assert evidence(descriptors=fds)["cleanup_uncertain"]
facts = evidence(descriptors=fds, errors=errors)
code, failure = supervisor_result(observation, facts, cli, wire.child, wire.link, "would_block", errors,
                                  hide + show, len(hide))
assert code == 1 and observation.keys().isdisjoint(failure) and failure["failures"] == ["OSError"]
assert "cursor_ordered" not in failure

# Pass the same serialized evidence to Go as the supervisor. Vary only the
# relevant field so another assertion cannot mask a missing check.
missing = dict(ordered)
del missing["cursor_ordered"]
facts = ordered["direct_children"]
uncertain = {**ordered, "direct_children": {**facts, "cleanup_uncertain": True}}
open_fd = {**ordered, "direct_children": {**facts, "descriptors_closed": False}}
reports = [ordered, unordered, missing, uncertain, open_fd, failure]

# Loss of one wait or delivery must leave the other wait independent.
for failure in (ChildProcessError, ProcessLookupError):
    wire = Wire()
    if failure == ChildProcessError:
        cli, sent = simulated(ChildProcessError())
    else:
        cli, sent = simulated(outstanding, exited, fail_delivery=True)
    expect_error(failure, lambda: finish(cli, wire.child))
    assert wire.deliveries == [signal.SIGKILL] and wire.child.status is not None
    assert sent == ([] if failure == ChildProcessError else [signal.SIGKILL])
    assert evidence()["ownership_lost"] == (failure == ChildProcessError)
    assert evidence()["delivery_failed"] == (failure == ProcessLookupError)
    assert evidence()["cleanup_uncertain"]

def read_error(error):
    def read(fd, size):
        raise error
    return read_primary(read, None, 1)
expect_error(RuntimeError, lambda: read_primary(lambda fd, size: b"", None, 1))
expect_error(RuntimeError, lambda: read_error(OSError(errno.EIO, "drain")))
expect_error(BlockingIOError, lambda: read_error(BlockingIOError(errno.EAGAIN, "empty")))
child, sent = simulated(outstanding, outstanding, outstanding)
ticks = iter([0, 0, 1])
chunks = []
def busy_drain():
    chunks.append(read_primary(lambda fd, size: b"x", None, 1))
expect_error(TimeoutError, lambda: finish_children([child], 1, busy_drain, lambda: next(ticks)))
assert chunks == [b"x"] and child.status is None and sent == [signal.SIGKILL]
child, sent = simulated(outstanding, exited)
expect_error(TimeoutError, lambda: finish_children([child], 1, None, lambda: 1))
assert child.status == 0 and not sent
print(json.dumps(reports))
`
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "-S", "-c", schemaPTYOwnership+cases)
	cmd.Env = []string{}
	result, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", result)
	var reports []json.RawMessage
	require.NoError(t, json.Unmarshal(result, &reports))
	require.Len(t, reports, 6)
	_, err = decodeSchemaPTYReport(reports[0])
	require.NoError(t, err)
	for i, raw := range reports[1:] {
		rejected, err := decodeSchemaPTYReport(raw)
		require.Error(t, err, "accepted invalid supervisor report %d", i+1)
		require.Empty(t, rejected.Output)
	}
}

type schemaPTYReport struct {
	Code              int
	Exceeded          bool
	Sent              bool
	Output            string
	Phases            [][]any
	CursorHidden      bool           `json:"cursor_hidden"`
	CursorVisible     bool           `json:"cursor_visible"`
	CursorOrdered     bool           `json:"cursor_ordered"`
	ModesRestored     bool           `json:"modes_restored"`
	DirectChildren    map[string]any `json:"direct_children"`
	WorkerContainment string         `json:"worker_containment"`
}

func decodeSchemaPTYReport(raw []byte) (schemaPTYReport, error) {
	var got schemaPTYReport
	if json.Unmarshal(raw, &got) != nil {
		return schemaPTYReport{}, errors.New("invalid schema PTY supervisor report")
	}
	if got.WorkerContainment != "unverified" || !maps.Equal(got.DirectChildren, map[string]any{
		"cli_reaped": true, "controller_reaped": true, "controller_completed": true,
		"foreground_verified": true, "drain_would_block": true, "descriptors_closed": true,
		"ownership_lost": false, "delivery_failed": false, "deadline_exceeded": false,
		"cleanup_uncertain": false,
	}) {
		return schemaPTYReport{}, errors.New("missing or inconsistent schema PTY cleanup evidence")
	}
	if !got.Sent || got.Exceeded || !got.ModesRestored {
		return schemaPTYReport{}, errors.New("missing signal, expired watchdog or unrestored terminal modes")
	}
	if !got.CursorHidden || !got.CursorVisible || !got.CursorOrdered {
		return schemaPTYReport{}, errors.New("expected a hidden cursor before dispatch and a complete show afterward")
	}
	return got, nil
}

type schemaPTYCase struct {
	name, mode, document, flag, frame string
	escape                            bool
	code                              int
}

func runSchemaPTYCases(run func(schemaPTYCase) bool) {
	for _, tc := range []schemaPTYCase{
		{"receipt interrupt", "result_interrupt_wait", schemaTestDocument, "--format", "schema check", false, 130},
		{"receipt terminate", "result_terminate_wait", schemaTestDocument, "--format", "schema check", false, 143},
		{"terminate with pending Escape", "result_terminate_wait", schemaTestDocument, "--format", "schema check", true, 143},
		{"interrupt displayed error", "result_interrupt_wait", "{}", "--format-error", "message", false, 1},
	} {
		if !run(tc) {
			// The previous supervisor may have left cleanup unconfirmed.
			return
		}
	}
}

func TestSchemaPTYStopsAfterFailure(t *testing.T) {
	visit := func(failAt int) []string {
		var visited []string
		runSchemaPTYCases(func(tc schemaPTYCase) bool {
			visited = append(visited, tc.name)
			return len(visited) != failAt
		})
		return visited
	}
	require.Equal(t, []string{"receipt interrupt", "receipt terminate"}, visit(2))
	require.Equal(t, []string{"receipt interrupt", "receipt terminate", "terminate with pending Escape", "interrupt displayed error"}, visit(0))
}

func schemaPTYResetAfter(output string, start int, resets []string) bool {
	for _, reset := range resets {
		if strings.LastIndex(output, reset) > start {
			return true
		}
	}
	return false
}

// Kitty keyboard flags use separate stacks on the main and alternate
// screens. A later pop cannot restore a push on the other screen.
var schemaPTYKeyboardControl = regexp.MustCompile("\x1b\\[(\\?(47|1047|1049)[hl]|[<>][0-9]*u)")

func schemaPTYScreenModesBalanced(output string) bool {
	var depth [2]int
	screen := 0
	for _, control := range schemaPTYKeyboardControl.FindAllString(output, -1) {
		switch control[len(control)-1] {
		case 'h':
			screen = 1
		case 'l':
			screen = 0
		case 'u':
			if control[2] == '>' {
				depth[screen]++
				continue
			}
			count := 1
			if digits := control[3 : len(control)-1]; digits != "" {
				var err error
				count, err = strconv.Atoi(digits)
				if err != nil {
					return false
				}
			}
			if count > depth[screen] {
				return false
			}
			depth[screen] -= count
		}
	}
	// Balanced pushes on the alternate screen do not restore the main screen.
	return screen == 0 && depth == [2]int{}
}

func schemaPTYMissingReset(output string) string {
	for enabled, resets := range map[string][]string{
		"\x1b[?2004h": {"\x1b[?2004l"},
		"\x1b[>4;2m":  {"\x1b[>4m", "\x1b[>4;0m"},
	} {
		if start := strings.LastIndex(output, enabled); start >= 0 && !schemaPTYResetAfter(output, start, resets) {
			return enabled
		}
	}
	if !schemaPTYScreenModesBalanced(output) {
		return "unbalanced keyboard modes or missing alternate-screen exit"
	}
	return ""
}

func TestSchemaPTYModeResetAfterLastEnable(t *testing.T) {
	require.Empty(t, schemaPTYMissingReset("plain output"))
	for _, tc := range []struct{ enable, reset string }{
		{"\x1b[?2004h", "\x1b[?2004l"},
		{"\x1b[>4;2m", "\x1b[>4m"},
		{"\x1b[>4;2m", "\x1b[>4;0m"},
	} {
		for _, incomplete := range []string{
			tc.enable,
			tc.enable + tc.reset[:len(tc.reset)-1],
			tc.reset + tc.enable,
			tc.enable + tc.reset + tc.enable,
		} {
			require.Equal(t, tc.enable, schemaPTYMissingReset(incomplete), "%q", incomplete)
		}
		require.Empty(t, schemaPTYMissingReset(tc.enable+tc.reset))
		require.Empty(t, schemaPTYMissingReset(tc.enable+tc.enable+tc.reset))
	}
	const push, pop, popOne = "\x1b[>1u", "\x1b[<u", "\x1b[<1u"
	const enter, leave = "\x1b[?1049h", "\x1b[?1049l"
	for _, unbalanced := range []string{
		push, push + "\x1b[<", push + "\x1b[<1", pop + push, push + pop + push,
		push + push + pop, push + push + popOne, push + "\x1b[<2u",
		push + "\x1b[?2004h\x1b[?2004l", push + enter + pop + leave,
		enter + push + leave + popOne, enter, enter + push + pop, enter + leave + enter,
	} {
		require.NotEmpty(t, schemaPTYMissingReset(unbalanced), "%q", unbalanced)
	}
	for _, balanced := range []string{
		push + pop, push + popOne, push + pop + push + popOne,
		push + push + popOne + pop, push + push + "\x1b[<2u",
		push + enter + push + pop + leave + popOne, enter + leave,
	} {
		require.Empty(t, schemaPTYMissingReset(balanced), "%q", balanced)
	}
}

func TestMainSchemaExplorerRestoresTerminalAfterSignal(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY fixture")
	}
	binary, err := os.Executable()
	require.NoError(t, err)
	// The guarded foreground PTY waits for a visible frame and hidden
	// cursor. An error explorer starts after the action's signal watcher stops.
	runSchemaPTYCases(func(tc schemaPTYCase) bool {
		return t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "schema.json")
			require.NoError(t, os.WriteFile(path, []byte(tc.document), 0o600))
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			probe := exec.CommandContext(ctx, python, "-I", "-S", "-c", schemaDirectChildPTY,
				tc.mode, filepath.Join(dir, "entered"), strconv.Itoa(os.Getpid()), binary,
				"-test.run=^TestMainDispatchProcess$", "--", "openai", "schema", "check",
				"--file", path, tc.flag, "explore")
			probe.Env = []string{"HOME=" + dir, "TERM=xterm-256color", "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1",
				"OPENAI_PICKER_SHELL=off", "OPENAI_BASE_URL=://broken", "OPENAI_CLI_TEST_PTY_FRAME=" + tc.frame}
			if tc.escape {
				probe.Env = append(probe.Env, "OPENAI_CLI_TEST_PTY_ESCAPE=1")
			}
			probe.Cancel = func() error { return probe.Process.Signal(syscall.SIGTERM) }
			probe.WaitDelay = 2 * time.Second
			result, err := probe.CombinedOutput()
			if err != nil {
				// Never echo raw output if reporting was interrupted or malformed.
				var failure struct {
					Phase             string          `json:"phase"`
					Failures          []string        `json:"failures"`
					FinalDrain        string          `json:"final_drain"`
					DirectChildren    map[string]bool `json:"direct_children"`
					ChildExits        map[string]*int `json:"child_exits"`
					WorkerContainment string          `json:"worker_containment"`
				}
				if json.Unmarshal(result, &failure) != nil || !failure.DirectChildren["cleanup_uncertain"] {
					t.Fatalf("schema PTY supervisor failed without a confirmed failure report: %v", err)
				}
				details, marshalErr := json.Marshal(failure)
				require.NoError(t, marshalErr)
				t.Fatalf("schema PTY supervisor failed, direct-child cleanup unconfirmed: %v %s", err, details)
			}
			require.NoError(t, ctx.Err(), "schema PTY supervisor deadline or cancellation")
			got, err := decodeSchemaPTYReport(result)
			require.NoError(t, err)
			require.Equal(t, tc.code, got.Code)
			require.Contains(t, got.Output, tc.frame)
			require.NotContains(t, got.Output, "Could not display the error.")
			if tc.escape {
				// escape_read records an empty PTY input queue. It cannot
				// establish whether the application consumed Escape or held it pending.
				require.Len(t, got.Phases, 2)
				require.NotEmpty(t, got.Phases[0])
				require.NotEmpty(t, got.Phases[1])
				require.Equal(t, "escape_read", got.Phases[0][0])
				require.Equal(t, "signal_sent", got.Phases[1][0])
			}
			require.Empty(t, schemaPTYMissingReset(got.Output), "incomplete terminal mode restoration")
		})
	})
}

func TestMainSchemaExplorerErrorFallback(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("Python 3 is required for the Unix PTY fixture")
	}
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("Bash is required for the Unix PTY fixture")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "synthetic-private.json")
	require.NoError(t, os.WriteFile(path, []byte("{}"), 0o600))
	// The numeric transform fails before startup. The original object
	// reaches startup with writable stderr but no controlling input terminal.
	for _, tc := range []struct {
		name, want string
		flags      []string
	}{
		{"numeric control", "1", []string{"--transform-error", "@keys|#", "--format-error", "json"}},
		{"numeric explorer", "Could not display the error.", []string{"--transform-error", "@keys|#", "--format-error", "explore"}},
		{"untransformed explorer", "Could not display the error.", []string{"--format-error", "explore"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"openai", "schema", "check", "--file", path}, tc.flags...)
			got := runFilesReceiptPTY(t, python, bash, dir, "://broken", args)
			require.Equal(t, 1, got.code)
			require.Empty(t, got.stdout)
			require.Equal(t, tc.want, strings.TrimSpace(got.stderr))
		})
	}
}

func TestMainSchemaGenerationPipesAndSignals(t *testing.T) {
	binary, err := os.Executable()
	require.NoError(t, err)
	for _, tc := range []struct {
		name, phase string
		signal      syscall.Signal
		format      string
	}{
		{"closed stderr", "notice", 0, ""},
		{"blocked stderr", "notice", syscall.SIGTERM, ""},
		{"interrupt pending request", "request", syscall.SIGINT, ""},
		{"interrupt pending request retaining candidate", "request", syscall.SIGINT, ""},
		{"terminate pending request", "request", syscall.SIGTERM, ""},
		{"closed stdout", "receipt", 0, ""},
		{"closed JSON stdout", "receipt", 0, "json"},
		{"blocked stdout", "receipt", syscall.SIGINT, ""},
		{"blocked JSON stdout", "receipt", syscall.SIGTERM, "json"},
		{"blocked receipt and diagnostic", "combined", syscall.SIGTERM, "json"},
		{"blocked explore fallback warning", "combined", syscall.SIGINT, "explore"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
			defer cancel()
			var calls atomic.Int32
			entered := make(chan struct{})
			disconnected := make(chan struct{})
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempt := calls.Add(1)
				checkSchemaTestRequest(t, r)
				if attempt == 1 {
					close(entered)
				}
				if tc.phase == "request" || tc.format == "explore" {
					select {
					case <-r.Context().Done():
						if attempt == 1 {
							close(disconnected)
						}
						return
					case <-ctx.Done():
						return
					case <-release:
					}
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, schemaTestResponse(schemaTestDocument))
			}))
			t.Cleanup(server.Close)

			dir := t.TempDir()
			path := filepath.Join(dir, "synthetic-private-output.json")
			args := append([]string{"-test.run=^TestMainDispatchProcess$", "--"}, schemaTestArgs(path)...)
			if tc.name == "interrupt pending request retaining candidate" {
				args = append(args, "--keep-candidate")
			}
			if tc.format != "" {
				args = append(args, "--format", tc.format)
			}
			child := exec.CommandContext(ctx, binary, args...)
			child.Env = append(schemaTestEnv(server), "OPENAI_CLI_MAIN_DISPATCH_PROCESS=1", "HOME="+t.TempDir(), "OPENAI_PICKER_SHELL=off")
			var stdout, stderr bytes.Buffer
			child.Stdout, child.Stderr = &stdout, &stderr
			var fillAfterNotice *os.File
			if tc.phase != "request" {
				reader, writer, err := os.Pipe()
				require.NoError(t, err)
				defer writer.Close()
				if tc.signal == 0 {
					require.NoError(t, reader.Close())
				} else {
					defer reader.Close()
					if tc.format == "explore" {
						fillAfterNotice = writer
					} else {
						fillAdminKeyOutputPipe(t, writer)
					}
				}
				switch tc.phase {
				case "notice":
					child.Stderr = writer
				case "combined":
					child.Stdout, child.Stderr = writer, writer
				default:
					child.Stdout = writer
				}
			}
			require.NoError(t, child.Start())
			defer func() {
				if child.ProcessState == nil {
					cancel()
					_ = child.Wait()
				}
			}()
			wantExit := 1
			if tc.signal != 0 {
				if tc.phase == "request" || fillAfterNotice != nil {
					select {
					case <-entered:
					case <-ctx.Done():
						t.Fatal("the server never received the request")
					}
				}
				if fillAfterNotice != nil {
					// Allow the paid notice, then block the redirected explorer warning.
					fillAdminKeyOutputPipe(t, fillAfterNotice)
					close(release)
				}
				if tc.phase != "request" {
					// Wait for staging or completed publication before interrupting the full pipe.
					require.Eventually(t, func() bool {
						entries, err := os.ReadDir(dir)
						if err != nil || len(entries) != 1 {
							return false
						}
						if tc.phase == "notice" {
							return strings.HasPrefix(entries[0].Name(), ".openai-schema-")
						}
						return entries[0].Name() == filepath.Base(path)
					}, 8*time.Second, 10*time.Millisecond)
					// Let the process enter the write after the filesystem checkpoint.
					time.Sleep(100 * time.Millisecond)
				}
				require.NoError(t, child.Process.Signal(tc.signal))
				wantExit = 128 + int(tc.signal)
			}
			var exit *exec.ExitError
			require.ErrorAs(t, child.Wait(), &exit)
			require.NoError(t, ctx.Err(), "the CLI stalled during %s", tc.phase)
			require.Equal(t, wantExit, exit.ExitCode(), "stderr: %s", stderr.String())
			require.Empty(t, stdout.String())
			require.NotContains(t, stderr.String(), "synthetic-private")
			if tc.phase == "request" {
				select {
				case <-disconnected:
				case <-ctx.Done():
					t.Fatal("server did not observe the interrupted request close")
				}
			}
			entries, err := os.ReadDir(dir)
			require.NoError(t, err)
			if tc.phase == "notice" {
				require.Zero(t, calls.Load())
			} else {
				require.EqualValues(t, 1, calls.Load())
			}
			if tc.phase == "notice" || tc.phase == "request" {
				require.Empty(t, entries)
				return
			}
			require.Len(t, entries, 1)
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, schemaTestDocument, string(data))
			if tc.phase == "combined" {
				return
			}
			require.Contains(t, stderr.String(), "saved")
			if tc.format == "json" {
				require.True(t, json.Valid(stderr.Bytes()), "invalid JSON diagnostic: %s", stderr.String())
			}
		})
	}
}
