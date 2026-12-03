"""Check cancellation during real CLI pagination on a dedicated Windows console."""
import argparse
import ctypes
from ctypes import wintypes
import http.server
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import threading
from urllib.parse import parse_qs, urlsplit

PROJECT = "proj_interrupt_fixture"
FIRST = "inventory_interrupt_first"
PATH = "/v1/organization/projects/" + PROJECT + "/api_keys"
ADMIN = "sk-admin-synthetic-interrupt-not-a-key"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class Pages(http.server.BaseHTTPRequestHandler):
    def log_message(self, *unused):
        pass

    def do_GET(self):
        request = urlsplit(self.path)
        query = parse_qs(request.query)
        expected = {"limit": ["1"]}
        if self.server.requests:
            expected["after"] = [FIRST]
        if (request.path != PATH or self.headers.get("Authorization") != "Bearer " + ADMIN
                or query != expected or self.server.requests >= 2):
            self.server.invalid.set()
            self.send_error(400, "Unexpected synthetic request")
            return
        self.server.requests += 1
        if self.server.requests == 1:
            page = {"object": "list", "data": [{"id": FIRST, "name": "Synthetic",
                    "object": "organization.project.api_key"}], "first_id": FIRST,
                    "last_id": FIRST, "has_more": True}
            data = json.dumps(page).encode("ascii")
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
            return
        self.server.waiting.set()
        self.connection.settimeout(20)
        try:
            if self.connection.recv(1) == b"":
                self.server.disconnected.set()
        except (ConnectionResetError, ConnectionAbortedError):
            self.server.disconnected.set()
        except socket.timeout:
            pass


def environment(home, url):
    env = {k: os.environ[k] for k in ("SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "PATH") if k in os.environ}
    for key in ("HOME", "USERPROFILE", "TMP", "TEMP", "TMPDIR", "APPDATA", "LOCALAPPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"):
        env[key] = str(home)
    env.update(OPENAI_ADMIN_KEY=ADMIN, OPENAI_API_KEY="sk-synthetic-not-a-key",
               OPENAI_BASE_URL=url + "/v1", OPENAI_CLI_NO_UPDATE_CHECK="1", OPENAI_CLI_NO_AUTO_UPDATE="1",
               NO_COLOR="1", TERM="dumb", HTTP_PROXY=url, HTTPS_PROXY=url, NO_PROXY="127.0.0.1")
    return env


def exercise(binary, home, signaler):
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Pages) as server:
        url = "http://127.0.0.1:" + str(server.server_port)
        server.waiting = threading.Event()
        server.disconnected = threading.Event()
        server.invalid = threading.Event()
        server.requests = 0
        worker = threading.Thread(target=server.serve_forever, daemon=True)
        worker.start()
        argv = [str(binary), "--format", "text", "projects", "api-keys", "list", PROJECT,
                "--limit", "1", "--max-items=-1"]
        try:
            with subprocess.Popen(argv, cwd=home, env=environment(home, url), stdin=subprocess.DEVNULL,
                                  stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
                try:
                    require(server.waiting.wait(10), "second page was never requested")
                    require(child.poll() is None, "CLI exited before signal")
                    signaler(child)
                    stdout, _ = child.communicate(timeout=10)
                    require(child.returncode != 0, "interrupt returned success")
                    require(FIRST.encode("ascii") in stdout, "interrupt lost first row")
                    require(server.disconnected.wait(5), "second HTTP request stayed open")
                    require(server.requests == 2, "unexpected request count")
                    require(not server.invalid.is_set(), "additional invalid inventory request")
                    return {"cli_exit": child.returncode, "get_requests": server.requests,
                            "preserved_first_row": True, "second_request_disconnected": True}
                finally:
                    if child.poll() is None:
                        child.kill()
                        child.communicate(timeout=5)
        finally:
            server.shutdown()
            worker.join()


def windows_worker(binary, home):
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)
    handler_type = ctypes.WINFUNCTYPE(wintypes.BOOL, wintypes.DWORD)
    kernel.SetConsoleCtrlHandler.argtypes = [ctypes.c_void_p, wintypes.BOOL]
    kernel.GetConsoleProcessList.argtypes = [ctypes.POINTER(wintypes.DWORD), wintypes.DWORD]
    kernel.GenerateConsoleCtrlEvent.argtypes = [wintypes.DWORD, wintypes.DWORD]
    # Clear any inherited Ctrl+C ignore flag before spawning the shipping binary.
    require(kernel.SetConsoleCtrlHandler(None, False), "enable Ctrl+C in private console")
    callback = handler_type(lambda event: event == 0)
    require(kernel.SetConsoleCtrlHandler(ctypes.cast(callback, ctypes.c_void_p), True),
            "protect the private controller")
    def deliver(child):
        clients = (wintypes.DWORD * 8)()
        count = kernel.GetConsoleProcessList(clients, len(clients))
        require(count == 2 and set(clients[:count]) == {os.getpid(), child.pid},
                "refusing to signal a shared or unverified console")
        require(kernel.GenerateConsoleCtrlEvent(0, 0), "send CTRL_C_EVENT to private console")
    result = exercise(binary, home, deliver)
    result["signal"] = "private Win32 CTRL_C_EVENT"
    return result


def main():
    args = argparse.ArgumentParser()
    args.add_argument("--binary", type=Path, required=True)
    args.add_argument("--worker-receipt", type=Path)
    args.add_argument("--posix-control", action="store_true")
    options = args.parse_args()
    binary = options.binary.resolve(strict=True)
    if options.worker_receipt:
        try:
            result = windows_worker(binary, options.worker_receipt.parent)
        except Exception as exc:
            options.worker_receipt.write_text(json.dumps({"error": str(exc)}), encoding="utf-8")
            raise
        options.worker_receipt.write_text(json.dumps(result), encoding="utf-8")
        return
    with tempfile.TemporaryDirectory() as directory:
        home = Path(directory)
        if options.posix_control:
            import signal
            require(os.name != "nt", "POSIX controls only support POSIX")
            result = exercise(binary, home, lambda child: child.send_signal(signal.SIGINT))
            result["signal"] = "POSIX SIGINT"
        else:
            require(os.name == "nt", "native Windows console required")
            receipt = home / "private-receipt.json"
            args = [sys.executable, "-I", "-B", str(Path(__file__).resolve()), "--binary",
                    str(binary), "--worker-receipt", str(receipt)]
            child = subprocess.run(args, cwd=home, env=environment(home, "http://127.0.0.1:1"),
                                   creationflags=subprocess.CREATE_NEW_CONSOLE, timeout=40)
            result = json.loads(receipt.read_bytes()) if receipt.exists() else {}
            require(child.returncode == 0 and result.get("second_request_disconnected"),
                    result.get("error", "private control worker failed"))
    print(json.dumps(result, sort_keys=True))


if __name__ == "__main__":
    main()
