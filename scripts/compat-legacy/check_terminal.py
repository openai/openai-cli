"""Run the merged CLI against a real PTY or ConPTY with isolated, synthetic state."""

import argparse
import base64
import ctypes
import errno
import json
import os
import platform
import queue
import re
import signal
import subprocess
import sys
import tempfile
import threading
import time
from pathlib import Path


class UnixTerminal:
    def __init__(self, args, env):
        import fcntl
        import pty
        import struct
        import termios

        self.status = None
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            try:
                fcntl.ioctl(1, termios.TIOCSWINSZ, struct.pack("HHHH", 32, 120, 0, 0))
                os.execve(args[0], args, env)
            finally:
                os._exit(127)
        self.input = self.fd
        self.output = self.fd

    def resize(self, columns, rows):
        import fcntl
        import struct
        import termios

        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, columns, 0, 0))

    def poll(self):
        if self.status is None:
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.status = os.waitstatus_to_exitcode(status)
        return self.status

    def close(self):
        if self.poll() is None:
            os.kill(self.pid, signal.SIGKILL)
            os.waitpid(self.pid, 0)
        os.close(self.fd)


class WindowsTerminal:
    def __init__(self, args, env):
        import msvcrt
        from ctypes import wintypes as wt

        kernel = ctypes.WinDLL("kernel32", use_last_error=True)
        handle = wt.HANDLE
        ptr = ctypes.c_void_p
        size = ctypes.c_size_t
        ph = ctypes.POINTER(handle)

        class Coord(ctypes.Structure):
            _fields_ = [("x", wt.SHORT), ("y", wt.SHORT)]

        class Startup(ctypes.Structure):
            _fields_ = [
                ("cb", wt.DWORD), ("reserved", wt.LPWSTR), ("desktop", wt.LPWSTR), ("title", wt.LPWSTR),
                ("x", wt.DWORD), ("y", wt.DWORD), ("width", wt.DWORD), ("height", wt.DWORD),
                ("cols", wt.DWORD), ("rows", wt.DWORD), ("fill", wt.DWORD), ("flags", wt.DWORD),
                ("show", wt.WORD), ("reserved_size", wt.WORD), ("reserved_ptr", ptr),
                ("stdin", handle), ("stdout", handle), ("stderr", handle),
            ]

        class ExtendedStartup(ctypes.Structure):
            _fields_ = [("startup", Startup), ("attributes", ptr)]

        class Process(ctypes.Structure):
            _fields_ = [("process", handle), ("thread", handle), ("pid", wt.DWORD), ("tid", wt.DWORD)]

        def method(name, result, *types):
            fn = getattr(kernel, name)
            fn.argtypes = types
            fn.restype = result
            return fn

        def checked(ok):
            if not ok:
                raise ctypes.WinError(ctypes.get_last_error())

        pipe = method("CreatePipe", wt.BOOL, ph, ph, ptr, wt.DWORD)
        self.handle_close = method("CloseHandle", wt.BOOL, handle)
        pc_create = method("CreatePseudoConsole", wt.LONG, Coord, handle, handle, wt.DWORD, ph)
        self.pc_resize = method("ResizePseudoConsole", wt.LONG, handle, Coord)
        self.pc_close = method("ClosePseudoConsole", None, handle)
        attr_init = method("InitializeProcThreadAttributeList", wt.BOOL, ptr, wt.DWORD, wt.DWORD, ctypes.POINTER(size))
        attr_add = method("UpdateProcThreadAttribute", wt.BOOL, ptr, wt.DWORD, size, ptr, size, ptr, ptr)
        attr_delete = method("DeleteProcThreadAttributeList", None, ptr)
        create = method("CreateProcessW", wt.BOOL, wt.LPCWSTR, wt.LPWSTR, ptr, ptr, wt.BOOL, wt.DWORD,
                        ptr, wt.LPCWSTR, ptr, ctypes.POINTER(Process))
        self.exit_code = method("GetExitCodeProcess", wt.BOOL, handle, ctypes.POINTER(wt.DWORD))
        self.terminate = method("TerminateProcess", wt.BOOL, handle, wt.UINT)
        self.wait = method("WaitForSingleObject", wt.DWORD, handle, wt.DWORD)
        self.coord = Coord
        self.dword = wt.DWORD
        input_read, input_write, output_read, output_write = (handle() for _ in range(4))
        checked(pipe(ctypes.byref(input_read), ctypes.byref(input_write), None, 0))
        checked(pipe(ctypes.byref(output_read), ctypes.byref(output_write), None, 0))
        self.pc = handle()
        rc = pc_create(Coord(120, 32), input_read, output_write, 0, ctypes.byref(self.pc))
        self.handle_close(input_read)
        self.handle_close(output_write)
        if rc != 0:
            raise OSError("CreatePseudoConsole HRESULT %08x" % (rc & 0xffffffff))
        self.input = msvcrt.open_osfhandle(input_write.value, os.O_WRONLY | os.O_BINARY)
        self.output = msvcrt.open_osfhandle(output_read.value, os.O_RDONLY | os.O_BINARY)
        count = size()
        attr_init(None, 1, 0, ctypes.byref(count))
        attributes = ctypes.create_string_buffer(count.value)
        checked(attr_init(attributes, 1, 0, ctypes.byref(count)))
        try:
            checked(attr_add(attributes, 0, 0x00020016, self.pc, ctypes.sizeof(handle), None, None))
            info = ExtendedStartup()
            info.startup.cb = ctypes.sizeof(info)
            # Suppress duplication of CI pipes. ConPTY supplies all three standard handles.
            info.startup.flags = 0x100  # STARTF_USESTDHANDLES with zero handle values.
            info.attributes = ctypes.addressof(attributes)
            process = Process()
            block = ctypes.create_unicode_buffer("\0".join(k + "=" + env[k] for k in sorted(env, key=str.upper)) + "\0")
            line = ctypes.create_unicode_buffer(subprocess.list2cmdline(args))
            checked(create(args[0], line, None, None, False, 0x80400, block, None,
                           ctypes.byref(info), ctypes.byref(process)))
            self.pid = process.pid
            self.process = process.process
            self.handle_close(process.thread)
        finally:
            attr_delete(attributes)

    def resize(self, columns, rows):
        rc = self.pc_resize(self.pc, self.coord(columns, rows))
        if rc != 0:
            raise OSError("ResizePseudoConsole HRESULT %08x" % (rc & 0xffffffff))

    def poll(self):
        if self.wait(self.process, 0) == 258:
            return None
        value = self.dword()
        if not self.exit_code(self.process, ctypes.byref(value)):
            raise ctypes.WinError(ctypes.get_last_error())
        return value.value

    def close(self):
        if self.poll() is None:
            self.terminate(self.process, 1)
            self.wait(self.process, 3000)
        os.close(self.input)
        self.pc_close(self.pc)
        self.handle_close(self.process)
        os.close(self.output)


ansi = re.compile(rb'\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)')


class Session:
    def __init__(self, args, env):
        self.terminal = (WindowsTerminal if os.name == "nt" else UnixTerminal)(args, env)
        self.data = bytearray()
        self.queue = queue.Queue()
        self.thread = threading.Thread(target=self.read, daemon=True)
        self.thread.start()

    def read(self):
        try:
            while True:
                part = os.read(self.terminal.output, 65536)
                if not part:
                    break
                for query, answer in ((b'\x1b[6n', b'\x1b[1;1R'), (b'\x1b]11;?', b'\x1b]11;rgb:1111/1111/1111\x1b\\'),
                                      (b'\x1b[c', b'\x1b[?1;2c')):
                    if query in part:
                        os.write(self.terminal.input, answer)
                self.queue.put(part)
        except OSError as exc:
            if exc.errno not in {errno.EIO, errno.EBADF, errno.EPIPE, errno.EINVAL}:
                self.queue.put(exc)

    def wait(self, fragment, start=0, timeout=15):
        end = time.monotonic() + timeout
        encoded = fragment.encode()
        while time.monotonic() < end:
            display = ansi.sub(b'', self.data[start:])
            if encoded in display:
                return len(self.data)
            try:
                part = self.queue.get(timeout=.15)
                if isinstance(part, Exception):
                    raise part
                self.data.extend(part)
            except queue.Empty:
                if self.terminal.poll() is not None:
                    break
        sample = ansi.sub(b'', self.data[start:]).decode('utf-8', 'replace')[-1800:]
        raise AssertionError(f"missing {fragment!r}. Synthetic terminal output: {sample!r}")

    def key(self, value):
        pos = len(self.data)
        os.write(self.terminal.input, value)
        time.sleep(.13)
        return pos

    def exit(self, expected):
        end = time.monotonic() + 10
        while time.monotonic() < end and self.terminal.poll() is None:
            time.sleep(.1)
        actual = self.terminal.poll()
        if actual not in expected:
            raise AssertionError(f"terminal exit {actual}, expected {expected}")
        return actual


def environment(root):
    env = {k: os.environ[k] for k in ('SystemRoot', 'WINDIR', 'ComSpec', 'PATHEXT', 'PATH') if k in os.environ}
    for key in ('HOME', 'ZDOTDIR', 'USERPROFILE', 'APPDATA', 'LOCALAPPDATA', 'TMP', 'TEMP', 'TMPDIR',
                'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME', 'XDG_CACHE_HOME'):
        env[key] = str(root)
    env.update(TERM="xterm-256color", LANG="en_US.UTF-8", NO_COLOR="1", OPENAI_CLI_NO_AUTO_UPDATE="1",
               OPENAI_CLI_NO_UPDATE_CHECK="1", OPENAI_BASE_URL="http://127.0.0.1:1/v1")
    return env


def windows_screen(pid):
    from ctypes import wintypes as w

    dll = ctypes.WinDLL('kernel32', use_last_error=True)
    def proc(name, result, *args):
        call = getattr(dll, name)
        call.restype, call.argtypes = result, args
        return call

    class Coord(ctypes.Structure):
        _fields_ = [('x', w.SHORT), ('y', w.SHORT)]

    class Rect(ctypes.Structure):
        _fields_ = [('left', w.SHORT), ('top', w.SHORT), ('right', w.SHORT), ('bottom', w.SHORT)]

    class Info(ctypes.Structure):
        _fields_ = [('size', Coord), ('cursor', Coord), ('attrs', w.WORD), ('rect', Rect), ('max_size', Coord)]

    class Cell(ctypes.Structure):
        _fields_ = [('char', w.WORD), ('attrs', w.WORD)]

    attach = proc('AttachConsole', w.BOOL, w.DWORD)
    detach = proc('FreeConsole', w.BOOL)
    create = proc('CreateFileW', w.HANDLE, w.LPCWSTR, w.DWORD, w.DWORD, ctypes.c_void_p, w.DWORD, w.DWORD, w.HANDLE)
    info = proc('GetConsoleScreenBufferInfo', w.BOOL, w.HANDLE, ctypes.POINTER(Info))
    read = proc('ReadConsoleOutputW', w.BOOL, w.HANDLE, ctypes.POINTER(Cell), Coord, Coord, ctypes.POINTER(Rect))
    close = proc('CloseHandle', w.BOOL, w.HANDLE)
    if not attach(pid):
        raise ctypes.WinError(ctypes.get_last_error())
    try:
        screen = create('CONOUT$', 0x80000000, 3, None, 3, 0, None)
        if screen == ctypes.c_void_p(-1).value:
            raise ctypes.WinError(ctypes.get_last_error())
        try:
            desc = Info()
            if not info(screen, ctypes.byref(desc)):
                raise ctypes.WinError(ctypes.get_last_error())
            region = desc.rect
            cols, rows = region.right - region.left + 1, region.bottom - region.top + 1
            if not (0 < cols <= 200 and 0 < rows <= 100):
                raise ValueError('unexpected native viewport dimensions')
            cells = (Cell * (cols * rows))()
            if not read(screen, cells, Coord(cols, rows), Coord(0, 0), ctypes.byref(region)):
                raise ctypes.WinError(ctypes.get_last_error())
            return {'columns': cols, 'rows': rows, 'text': [
                ''.join(chr(cells[i * cols + j].char) for j in range(cols)) for i in range(rows)
            ], 'attributes': [[cells[i * cols + j].attrs for j in range(cols)] for i in range(rows)]}
        finally:
            close(screen)
    finally:
        detach()


def capture_frame(path, frames, stage, session, size):
    if path is None:
        return
    # Let the final repaint enter the transcript before taking the snapshot.
    deadline = time.monotonic() + .2
    while time.monotonic() < deadline:
        try:
            part = session.queue.get(timeout=.03)
            if isinstance(part, Exception):
                raise part
            session.data.extend(part)
        except queue.Empty:
            pass
    frame = {'stage': stage, 'size': size, 'vt_bytes': base64.b64encode(session.data).decode('ascii')}
    if os.name == 'nt':
        worker = subprocess.run([sys.executable, '-IB', str(Path(__file__).resolve()), '--read-native-frame',
                                 str(session.terminal.pid)], creationflags=subprocess.DETACHED_PROCESS,
                                capture_output=True, text=True, timeout=6)
        if worker.returncode == 0:
            frame['native'] = json.loads(worker.stdout)
        else:
            frame['native_error'] = (worker.stderr.splitlines() or ['no diagnostic'])[-1]
    frames.append(frame)
    path.write_text(json.dumps({'system': platform.system(), 'frames': frames}) + '\n', encoding='utf-8')


def explore(binary, root, capture=None):
    frames = []
    s = Session([binary, 'explore', '--full-screen'], environment(root))
    try:
        s.wait('Ctrl+G compact')
        s.key(b'count tokens offline')
        s.wait('tokenizer count')
        s.wait('Ctrl+G expand', s.key(b'\x07'))
        s.wait('Ctrl+G compact', s.key(b'\x07'))
        capture_frame(capture, frames, 'before-resize', s, [120, 32])
        pos = len(s.data)
        s.terminal.resize(30, 8)
        try:
            s.wait('Resize to at least', pos)
        finally:
            capture_frame(capture, frames, 'after-resize-before-enter', s, [30, 8])
        s.key(b'\r')
        assert s.terminal.poll() is None, 'Enter submitted at tiny size'
        pos = len(s.data)
        s.terminal.resize(120, 32)
        s.wait('tokenizer count', pos)
        s.key(b'\x1b')
        return {'modes': ['expanded', 'compact', 'expanded'], 'query_retained_after_resize': True,
                'tiny_enter_ignored': True, 'cancel_exit': s.exit((130,))}
    finally:
        s.terminal.close()


def limits(binary, root):
    env = environment(root)
    addr, log = root/'address', root/'requests'
    fixture = Path('scripts/demos/limits-workspace/server.py').resolve(strict=True)
    with subprocess.Popen([sys.executable, '-IB', str(fixture), str(addr), str(log),
                           str(root/'meta'), str(root/'gates')], env=env) as server:
        s = None
        try:
            end = time.monotonic() + 12
            while not addr.is_file() and server.poll() is None and time.monotonic() < end:
                time.sleep(.1)
            url = addr.read_text().strip() + '/rate-update/v1'
            assert url.startswith('http://127.0.0.1:'), 'invalid fixture address'
            env.update(OPENAI_BASE_URL=url, OPENAI_ADMIN_KEY='synthetic-demo-admin-key')
            s = Session([binary, '--base-url', url, 'projects', 'limits', '--project-id', 'proj_demo'], env)
            s.wait('Set hard spend limit')
            def rates():
                return sum(row['path'].endswith('rate_limits') for row in map(json.loads, log.read_text().splitlines()))
            initial = rates()
            assert initial == 1, f'initial rate requests: {initial}'
            s.key(b'r')
            end = time.monotonic() + 8
            while rates() <= initial and time.monotonic() < end:
                time.sleep(.06)
            assert rates() > initial, 'refresh did not fetch rate limits'
            s.key(b'\t')
            s.key(b'\t')
            s.wait('rl_demo')
            s.wait('Requests / minute', s.key(b'\r'))
            s.key(b'\x01\x0b')
            s.key(b'250')
            for _ in range(7):
                s.key(b'\t')
            s.wait('Back', s.key(b'\r'))
            s.wait('Review change', s.key(b'\x1b'))
            s.key(b'\x03')
            code = s.exit((130,))
            rows = list(map(json.loads, log.read_text().splitlines()))
            assert rows and all(row['method'] == 'GET' for row in rows), 'unexpected fixture mutation'
            return {'initial_rate_requests': initial, 'final_rate_requests': rates(),
                    'all_requests_read_only': True, 'review_cancel_exit': code}
        finally:
            if s:
                s.terminal.close()
            server.terminate()


if __name__ == '__main__':
    if len(sys.argv) == 3 and sys.argv[1] == '--read-native-frame':
        print(json.dumps(windows_screen(int(sys.argv[2]))))
        sys.exit(0)
    parser = argparse.ArgumentParser()
    parser.add_argument('--capture', type=Path)
    parser.add_argument('--pr', required=True, choices=['405', '748'])
    parser.add_argument('--binary', required=True)
    options = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix='compat-tty-') as home:
        binary = str(Path(options.binary).resolve(strict=True))
        result = limits(binary, Path(home)) if options.pr == '405' else explore(binary, Path(home), options.capture)
    print(json.dumps({'pr': int(options.pr), 'system': platform.system(), 'result': result}))
