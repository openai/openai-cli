#!/usr/bin/env python3
"""Serve two pages per report, using the same two projects in both scenes."""

import json
import signal
import sys
import threading
from datetime import datetime, timezone
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

DAY = 86400
# Each active day has project ID, requests, input tokens, output tokens and cents.
PROJECTS = [("proj_alpha", 11, 7500, 1200, 118), ("proj_beta", 4, 2500, 300, 38)]


def page(start, usage, grouped, second):
    rows = PROJECTS
    if not grouped:
        rows = [(None, *(sum(column) for column in list(zip(*PROJECTS))[1:]))]
    results = []
    for project, requests, inputs, outputs, cents in rows:
        if usage:
            row = {
                "object": "organization.usage.completions.result",
                "num_model_requests": requests,
                "input_tokens": inputs,
                "output_tokens": outputs,
            }
        else:
            row = {
                "object": "organization.costs.result",
                "amount": {"currency": "usd", "value": cents / 100},
            }
        if grouped:
            row["project_id"] = project
        results.append(row)
    buckets = []
    for day in range(4, 7) if second else range(4):
        t = start + DAY * day
        buckets.append(
            {
                "object": "bucket",
                "start_time": t,
                "end_time": t + DAY,
                "results": results if day in (1, 5) else [],
            }
        )
    return json.dumps(
        {
            "object": "page",
            "data": buckets,
            "has_more": not second,
            "next_page": None if second else "second",
        }
    ).encode()


def main():
    stop = threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: stop.set())
    end = int(
        datetime.now(timezone.utc).replace(hour=0, minute=0, second=0, microsecond=0).timestamp()
    )
    start = end - 7 * DAY
    expected = [
        (scene, route, second)
        for scene in ("before", "after")
        for route in ("usage/completions", "costs")
        for second in (False, True)
    ]
    received = []

    class Server(HTTPServer):
        def handle_error(self, request, client_address):
            received.append(None)
            stop.set()

    class Fixture(BaseHTTPRequestHandler):
        timeout = 5

        def log_message(self, *_):
            pass

        def do_GET(self):
            if len(received) >= len(expected):
                received.append(None)
                self.send_error(400, "Too many requests")
                return
            scene, route, second = expected[len(received)]
            usage = route == "usage/completions"
            grouped = scene == "before"
            query = {
                "start_time": [str(start)],
                "end_time": [str(end)],
                "bucket_width": ["1d"],
                "limit": ["31" if usage else "180"],
            }
            if grouped:
                query["group_by[]"] = ["project_id"]
            if second:
                query["page"] = ["second"]
            url = urlsplit(self.path)
            if (
                url.path != f"/{scene}/organization/{route}"
                or parse_qs(url.query, keep_blank_values=True) != query
                or self.headers.get("Authorization") != "Bearer synthetic-summary-admin"
                or self.headers.get("OpenAI-Organization") != "org_demo"
                or self.headers.get("OpenAI-Project") is not None
            ):
                received.append(None)
                self.send_error(400, "Unexpected request")
                return
            body = page(start, usage, grouped, second)
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            self.wfile.flush()
            received.append((scene, route, second))

    with Server(("127.0.0.1", 0), Fixture) as server:
        server.timeout = 0.1
        address = Path(sys.argv[1])
        temp = address.with_suffix(".tmp")
        temp.write_text(f"http://127.0.0.1:{server.server_port}\n")
        temp.replace(address)
        while not stop.is_set():
            server.handle_request()
    if received != expected:
        raise SystemExit("Expected exactly two pages per source in each scene.")
    Path(sys.argv[2]).write_text(
        json.dumps({"start": start, "end": end, "requests": received}) + "\n"
    )


if __name__ == "__main__":
    main()
