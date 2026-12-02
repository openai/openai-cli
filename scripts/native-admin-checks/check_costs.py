"""Run the synthetic historical costs ledger through a platform's native CLI."""
import argparse
import csv
import hashlib
import io
import json
import os
import platform
import subprocess
import sys
import tempfile
import threading
from collections import defaultdict
from decimal import Decimal, localcontext
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


START = 1780272000  # June 1, 2026, 00:00 UTC
END = 1780531200  # June 4, 2026, 00:00 UTC
ABSENT = object()
PAGES = [
    [("proj_alpha", "usd", "9007199254740993.000000000000000001"),
     ("proj_alpha", "eur", "1.035"), (ABSENT, "usd", "0.045"),
     ("proj_beta", "gbp", "-1.25")],
    [("proj_alpha", "usd", "-9007199254740992"), (None, "usd", "-0.005"),
     ("proj_beta", "gbp", "10.5"), ("proj,comma", "usd", "1.20")],
    [("proj_alpha", "usd", "-0.02"), ("proj_alpha", "eur", "-2.035"),
     ("proj_beta", "gbp", "-8.75"), ("proj,comma", "usd", "-0.70")],
]
GOLDEN = [
    (None, "usd", "0.04"), ("proj,comma", "usd", "0.5"),
    ("proj_alpha", "eur", "-1"), ("proj_alpha", "usd", "0.980000000000000001"),
    ("proj_beta", "gbp", "0.5"),
]
CURSORS = ["", "page+two/==", "third page+09/="]


def check_ledger():
    with localcontext() as ctx:
        ctx.prec = 100
        totals = defaultdict(Decimal)
        for page in PAGES:
            for project, currency, amount in page:
                totals[None if project is ABSENT else project, currency] += Decimal(amount)
        assert totals == {(p, c): Decimal(a) for p, c, a in GOLDEN}


def wire_page(index, selected_projects):
    results = []
    for project, currency, amount in PAGES[index]:
        if selected_projects and project not in selected_projects:
            continue
        fields = ['"object":"organization.costs.result"',
                  '"amount":{"value":' + amount + ',"currency":' + json.dumps(currency) + '}']
        if project is not ABSENT:
            fields.append('"project_id":' + json.dumps(project))
        results.append("{" + ",".join(fields) + "}")
    day = START + 86400 * index
    bucket = ('{"object":"bucket","start_time":' + str(day) + ',"end_time":'
              + str(day + 86400) + ',"results":[' + ",".join(results) + "]}")
    next_cursor = CURSORS[index + 1] if index + 1 < len(PAGES) else None
    return ('{"object":"page","has_more":' + json.dumps(next_cursor is not None)
            + ',"next_page":' + json.dumps(next_cursor) + ',"data":[' + bucket + "]}").encode()


def isolated_environment(profile, endpoint):
    env = {
        "HOME": profile, "USERPROFILE": profile, "XDG_CONFIG_HOME": profile,
        "APPDATA": profile, "LOCALAPPDATA": profile, "TMP": profile, "TEMP": profile,
        "TMPDIR": profile, "PATH": os.defpath, "TERM": "dumb", "NO_COLOR": "1",
        "CI": "1", "OPENAI_CLI_NO_UPDATE_CHECK": "1", "OPENAI_CLI_NO_AUTO_UPDATE": "1",
        "HTTP_PROXY": endpoint, "HTTPS_PROXY": endpoint, "NO_PROXY": "127.0.0.1",
        "OPENAI_BASE_URL": endpoint + "/v1", "OPENAI_ADMIN_KEY": "synthetic-ledger-admin",
    }
    if os.name == "nt":
        for key in ("SystemRoot", "WINDIR"):
            if key in os.environ:
                env[key] = os.environ[key]
    return env


def run(binary, name, flags, projects=(), fail=False):
    requests = []

    class Costs(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def do_GET(self):
            url = urlsplit(self.path)
            qs = parse_qs(url.query, keep_blank_values=True)
            cursor = qs.get("page", [""])[0]
            requests.append((url.path, qs, self.headers.get("Authorization") == "Bearer synthetic-ledger-admin"))
            if cursor not in CURSORS:
                status = 400
                payload = b'{"error":{"type":"invalid_request_error","message":"unknown fixture cursor"}}'
            elif fail and cursor == CURSORS[2]:
                status = 403
                payload = b'{"error":{"type":"permission_error","message":"fixture denied"}}'
            else:
                status, payload = 200, wire_page(CURSORS.index(cursor), qs.get("project_ids[]", []))
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(payload)))
            self.end_headers()
            self.wfile.write(payload)

    with ThreadingHTTPServer(("127.0.0.1", 0), Costs) as server, tempfile.TemporaryDirectory() as profile:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            endpoint = "http://127.0.0.1:" + str(server.server_port)
            project_flags = [arg for project in projects for arg in ("--project-id", project)]
            result = subprocess.run(
                [str(binary), "costs", "report", "--from", "2026-06-01", "--to", "2026-06-04",
                 *project_flags, *flags], stdin=subprocess.DEVNULL, env=isolated_environment(profile, endpoint),
                cwd=profile, capture_output=True, timeout=30)
        finally:
            server.shutdown()
            worker.join()

    assert len(requests) == len(CURSORS), (name, "expected three requests", len(requests))
    for (path, query, admin), cursor in zip(requests, CURSORS):
        expected = {"start_time": [str(START)], "end_time": [str(END)], "bucket_width": ["1d"],
                    "group_by[]": ["project_id"], "limit": ["180"]}
        if cursor:
            expected["page"] = [cursor]
        if projects:
            expected["project_ids[]"] = list(projects)
        assert (path, query, admin) == ("/v1/organization/costs", expected, True), (name, "request mismatch")
    if fail:
        assert result.returncode == 1 and not result.stdout, (name, result.returncode)
        if name == "fail-json":
            assert json.loads(result.stderr) == {"type": "permission_error", "message": "fixture denied"}
        else:
            assert b"403" in result.stderr and b"organization costs" in result.stderr, name
    else:
        assert result.returncode == 0 and not result.stderr, name
    return result, len(requests)


def verify_rows(raw, fmt, expected):
    if fmt == "default":
        lines = raw.decode("utf-8").splitlines()
        assert lines[:1] == ["Period: 2026-06-01 to 2026-06-04 UTC (end exclusive)"], "incorrect UTC period"
        assert [line.split() for line in lines[1:]] == [["PROJECT", "CURRENCY", "AMOUNT"]] + [
            [p if p is not None else "(unattributed)", c, a] for p, c, a in expected
        ], "default table differs from independent ledger"
    elif fmt == "json":
        assert json.loads(raw) == {
            "from": "2026-06-01", "to": "2026-06-04", "timezone": "UTC",
            "start_time": START, "end_time": END, "group_by": "project",
            "rows": [{"project_id": p, "currency": c, "amount": a} for p, c, a in expected],
        }, "JSON differs from independent ledger"
    else:
        if any(p == "proj,comma" for p, _, _ in expected):
            assert b'"proj,comma",' in raw, "CSV must quote comma-bearing project IDs"
        rows = list(csv.reader(io.StringIO(raw.decode("utf-8"), newline="")))
        assert rows == [["project_id", "currency", "amount"]] + [
            [p or "", c, a] for p, c, a in expected
        ], "CSV differs from independent ledger"


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--binary", required=True, type=Path, help="Native shipping openai executable")
    parser.add_argument("--output", required=True, type=Path, help="Fresh directory for synthetic evidence")
    args = parser.parse_args()
    if not __debug__:
        parser.error("Run Python without -O so every assertion executes.")
    binary = args.binary.resolve(strict=True)
    with binary.open("rb") as stream:
        magic = stream.read(4)
    system = platform.system()
    if system == "Linux" and magic == b"\x7fELF":
        binary_format = "ELF"
    elif system == "Windows" and magic[:2] == b"MZ":
        binary_format = "PE"
    elif system == "Darwin" and magic.hex() in {"cffaedfe", "feedfacf", "cafebabe", "cafebabf"}:
        binary_format = "Mach-O"
    else:
        parser.error("The executable format does not match the Python host.")
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)
    if any(output.iterdir()):
        parser.error("Output directory must be empty to distinguish each run.")

    check_ledger()
    runs = []
    projects = ("proj_alpha", "proj_beta")
    for scope, filters, fail in (("all", (), False), ("selected", projects, False), ("fail", (), True)):
        expected = [(p, c, a) for p, c, a in GOLDEN if not filters or p in filters]
        formats = [("json", ["--format", "json"]), ("csv", ["--export", "csv"])]
        if scope == "all":
            formats.append(("default", []))
        for fmt, flags in formats:
            name = scope + "-" + fmt
            result, requests = run(binary, name, flags, filters, fail)
            if not fail:
                verify_rows(result.stdout, fmt, expected)
            runs.append({"case": name, "requests": requests, "exit": result.returncode,
                         "stdout_bytes": len(result.stdout), "expected_rows": 0 if fail else len(expected)})

    fingerprint = hashlib.sha256()
    with binary.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            fingerprint.update(block)
    summary = {
        "status": "passed", "platform": system, "release": platform.release(), "binary_format": binary_format,
        "machine": platform.machine(), "python": sys.version.split()[0], "sha256": fingerprint.hexdigest(),
        "processes": len(runs), "requests": sum(r["requests"] for r in runs),
        "rows": len(GOLDEN), "records": sum(map(len, PAGES)), "currencies": 3,
        "failure_page": 3, "failure_http": 403, "cases": runs,
    }
    (output / "result.json").write_text(json.dumps(summary, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(summary))


if __name__ == "__main__":
    main()
