#!/usr/bin/env python3
"""Check a native openai CLI against a stateful loopback project rate-limit API."""
import argparse
import contextlib
import hashlib
import http.server
import json
import os
import pathlib
import platform
import re
import subprocess
import sys
import tempfile
import threading
import urllib.parse

ADMIN_KEY = "synthetic-local-admin"
RATE_ID = "rl_shared"
SHORT = ("projects", "rate-limits")
ADMIN = ("admin", "projects", "rate-limits")
FULL = ("admin", "organization", "projects", "rate-limits")
COLON = ("admin:organization:projects:rate-limits",)
MINUTE = "max_tokens_per_1_minute"
DAY = "max_tokens_per_1_day"
DENIAL = {"type": "permission_error", "code": "fixture_denied", "message": "Synthetic project access denied."}


class CheckFailed(Exception):
    """A fixed probe diagnostic that contains no command output or request data."""


def check(condition, message):
    if not condition:
        raise CheckFailed(message)


def same_json(actual, expected):
    # Python considers False and 0 equal. The CLI must preserve their JSON types.
    return json.dumps(actual, sort_keys=True) == json.dumps(expected, sort_keys=True)


def record(daily):
    return {"object": "project.rate_limit", "id": RATE_ID, "model": "synthetic-model",
            MINUTE: 120, DAY: daily, "batch_1_day_max_input_tokens": 321,
            "opaque_extension": {"sample": "retained"}}


def runtime_info():
    system = platform.system()
    release = platform.release()
    name = system.lower()
    if system == "Linux" and re.fullmatch(r"4\.4\.0-[0-9]+-Microsoft", release, re.I):
        name = "wsl1"
    elif system == "Linux" and "microsoft" in release.lower():
        name = "wsl-unclassified"
    return {"platform": name, "system": system, "release": release, "architecture": platform.machine(),
            "python": platform.python_version()}


def binary_info(binary):
    h = hashlib.sha256()
    with binary.open("rb") as f:
        header = f.read(4)
        h.update(header)
        for block in iter(lambda: f.read(1024 * 1024), b""):
            h.update(block)
    if header[:2] == b"MZ":
        kind = "PE"
    elif header == b"\x7fELF":
        kind = "ELF"
    elif header.hex() in ("cffaedfe", "feedfacf", "cefaedfe", "feedface", "cafebabe", "bebafeca", "cafebabf", "bfbafeca"):
        kind = "Mach-O"
    else:
        kind = "unrecognized"
    return {"name": binary.name, "sha256": h.hexdigest(), "format": kind}


class API(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def respond(self, status, obj):
        data = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def dispatch(self):
        parts = urllib.parse.urlsplit(self.path)
        route = re.fullmatch(r"/v1/organization/projects/([^/]+)/rate_limits(?:/([^/]+))?", parts.path)
        size = int(self.headers.get("Content-Length", 0))
        raw = self.rfile.read(size)
        try:
            body = json.loads(raw) if raw else None
        except (ValueError, UnicodeDecodeError):
            body = "invalid JSON"
        authenticated = self.headers.get("Authorization") == "Bearer " + ADMIN_KEY
        call = {"method": self.command, "path": parts.path, "query": parts.query,
                "body": body, "admin_credential_matched": authenticated}
        self.server.calls.append(call)

        def send(status, payload):
            call["status"] = status
            self.respond(status, payload)

        if not authenticated:
            send(401, {"error": {"message": "Incorrect synthetic credential."}})
            return
        if not route:
            send(404, {"error": {"message": "Unknown synthetic route."}})
            return
        project, rate = route.groups()
        state = self.server.state
        if self.command == "GET" and rate is None and project in (*state, "proj_empty"):
            send(200, {"object": "list", "data": [state[project]] if project in state else [], "has_more": False})
            return
        if self.command != "POST" or rate != RATE_ID or project not in state:
            send(404, {"error": {"message": "Unknown synthetic route."}})
            return
        if project == "proj_forbidden":
            send(403, {"error": DENIAL})
            return
        if not isinstance(body, dict) or len(body) != 1 or next(iter(body), "") not in (MINUTE, DAY):
            send(400, {"error": {"message": "Invalid synthetic update field."}})
            return
        if type(next(iter(body.values()))) is not int:
            send(400, {"error": {"message": "Expected an integer."}})
            return
        state[project].update(body)
        send(200, state[project])

    do_GET = dispatch
    do_POST = dispatch


class FixtureServer(http.server.HTTPServer):
    handler_failed = False

    def handle_error(self, request, client_address):
        # The default handler prints the exception and its unchecked message.
        self.handler_failed = True


@contextlib.contextmanager
def fixture(initial):
    with FixtureServer(("127.0.0.1", 0), API) as server:
        server.state = {key: dict(value) for key, value in initial.items()}
        server.calls = []
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield server
        finally:
            server.shutdown()
            thread.join()


def cli_environment(home, server):
    env = {k: home for k in ("HOME", "USERPROFILE", "XDG_CONFIG_HOME", "XDG_CACHE_HOME",
                              "APPDATA", "LOCALAPPDATA", "TMPDIR", "TEMP", "TMP")}
    endpoint = "http://127.0.0.1:%d" % server.server_port
    env.update({"NO_COLOR": "1", "FORCE_COLOR": "0", "TERM": "dumb", "CI": "1",
                "OPENAI_CLI_NO_UPDATE_CHECK": "1", "OPENAI_CLI_NO_AUTO_UPDATE": "1",
                "HTTP_PROXY": endpoint, "HTTPS_PROXY": endpoint, "NO_PROXY": "127.0.0.1",
                "OPENAI_BASE_URL": endpoint + "/v1",
                "OPENAI_ADMIN_KEY": ADMIN_KEY, "OPENAI_API_KEY": "synthetic-local-user"})
    if os.name == "nt":
        env["SystemRoot"] = os.environ["SystemRoot"]
        env["WINDIR"] = env["SystemRoot"]
        env["PATH"] = str(pathlib.Path(env["SystemRoot"]) / "System32")
    else:
        env["PATH"] = "/usr/bin:/bin"
    return env


def exercise(binary, receipt):
    a, b, forbidden = "proj_a", "proj_b", "proj_forbidden"
    initial = {a: record(9007199254740993), b: record(9007199254740995), forbidden: record(9007199254740999)}
    zero = {**initial[a], MINUTE: 0}
    daily = {**zero, DAY: 9007199254740997}
    with fixture(initial) as server, tempfile.TemporaryDirectory() as home:
        env = cli_environment(home, server)

        def run(name, argv, project, body=None, denied=False):
            call_count = len(server.calls)
            entry = {"case": name, "argv": list(argv)}
            receipt["cases"].append(entry)
            result = subprocess.run([str(binary), *argv], input=b"", capture_output=True,
                                    cwd=home, env=env, timeout=30)
            calls = server.calls[call_count:]
            entry.update({"exit": result.returncode, "request_count": len(calls),
                          "stdout_bytes": len(result.stdout), "stderr_bytes": len(result.stderr)})
            check(not server.handler_failed, name + ": fixture failed to handle a request")
            check(len(calls) == 1, name + ": expected exactly one request")
            path = "/v1/organization/projects/" + project + "/rate_limits"
            expected = {"method": "GET" if body is None else "POST",
                        "path": path if body is None else path + "/" + RATE_ID,
                        "query": "", "body": body, "admin_credential_matched": True, "status": 403 if denied else 200}
            check(same_json(calls[0], expected), name + ": scoped request, credential, body, or HTTP status differs")
            entry["requests"] = [{key: expected[key] for key in ("method", "path", "status")}]
            check(result.returncode == (1 if denied else 0), name + ": incorrect exit status")
            if denied:
                check(not result.stdout and same_json(json.loads(result.stderr), DENIAL), name + ": incorrect structured error")
                entry["error_type"] = DENIAL["type"]
            else:
                check(not result.stderr, name + ": unexpected stderr")
            return result.stdout.decode("utf-8")

        def read(name, verb, project, expected, route=SHORT):
            data = json.loads(run(name, (*route, verb, project, "--format", "jsonl"), project))
            check(same_json(data, expected), name + ": readback differs")

        def update(name, verb, project, field, value, expected, route=SHORT):
            argv = (*route, verb, "--project-id", project, "--rate-limit-id", RATE_ID,
                    "--" + field.replace("_", "-"), str(value), "--format", "json")
            data = json.loads(run(name, argv, project, {field: value}))
            check(same_json(data, expected), name + ": update output differs")

        try:
            read("initial list", "list", a, initial[a])
            update("short update sets explicit zero", "update", a, MINUTE, 0, zero)
            read("short list reads persisted zero", "list", a, zero)
            read("long list reads persisted zero", "list-rate-limits", a, zero, FULL)
            read("same rate ID in other project stays unchanged", "list", b, initial[b])
            update("long update sets exact daily tokens", "update-rate-limit", a, DAY, daily[DAY], daily, COLON)
            read("short list reads long update", "list", a, daily, ADMIN)
            read("long list reads long update", "list-rate-limits", a, daily)
            out = run("readable daily and batch units", (*SHORT, "list", a, "--format", "text"), a)
            expected_text = ("Object: project.rate_limit\nID: rl_shared\nModel: synthetic-model\n"
                             "Max tokens per minute: 0\nMax tokens per day: 9007199254740997\n"
                             "Max batch input tokens per day: 321\nOpaque extension:\n  Sample: retained\n")
            check(out.replace("\r\n", "\n") == expected_text, "readable output differs")
            out = run("project-specific empty text", (*SHORT, "list", "proj_empty", "--format", "text"), "proj_empty")
            check(out.replace("\r\n", "\n") == "No rate limits returned for proj_empty.\n", "empty text differs")
            for verb in ("update", "update-rate-limit"):
                argv = (*SHORT, verb, forbidden, RATE_ID, "--max-tokens-per-1-minute", "17", "--format-error", "json")
                run("denied " + verb, argv, forbidden, {MINUTE: 17}, denied=True)
            read("denied writes preserve denied project", "list", forbidden, initial[forbidden])
            read("denied writes preserve first project", "list", a, daily)
            read("denied writes preserve second project", "list-rate-limits", b, initial[b])
            expected_state = {**initial, a: daily}
            check(same_json(server.state, expected_state), "final scoped state differs")
            receipt["final_state"] = expected_state
        finally:
            receipt["request_count"] = len(server.calls)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=pathlib.Path)
    parser.add_argument("--output", required=True, type=pathlib.Path)
    parser.add_argument("--expect-platform", choices=["windows", "wsl1", "darwin", "linux"])
    args = parser.parse_args()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    binary = args.binary.resolve()
    receipt = {"status": "fail", "passed": False, "runtime": runtime_info(), "cases": []}
    try:
        receipt["binary"] = binary_info(binary)
        system = receipt["runtime"]["system"]
        expected_kind = {"Linux": "ELF", "Darwin": "Mach-O", "Windows": "PE"}.get(system)
        check(receipt["binary"]["format"] == expected_kind, "CLI format does not match Python host")
        check(not args.expect_platform or receipt["runtime"]["platform"] == args.expect_platform,
              "observed platform differs from --expect-platform")
        exercise(binary, receipt)
        receipt.update(status="pass", passed=True)
    except Exception as exc:
        receipt["error_type"] = type(exc).__name__
        if isinstance(exc, CheckFailed):
            receipt["failed_check"] = str(exc)
    receipt["case_count"] = len(receipt["cases"])
    target = output / "result.json"
    with tempfile.NamedTemporaryFile("w", encoding="utf-8", dir=output, delete=False) as tmp:
        json.dump(receipt, tmp, indent=2)
        tmp.write("\n")
    os.replace(tmp.name, target)
    print(f"{receipt['status']} | {receipt['runtime']['platform']} | {receipt['case_count']} CLI cases")
    if not receipt["passed"]:
        print(receipt.get("failed_check", receipt["error_type"]), file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as exc:
        # For example, writing the receipt itself can fail.
        print(type(exc).__name__, file=sys.stderr)
        sys.exit(1)
