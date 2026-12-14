#!/usr/bin/env python3
"""One isolated fixture per recording. Check the request before recording it."""
import json
import signal
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

stop = False
received = []
failed = False
settings = {"object": "project.service_tier_settings", "default": "standard", "enabled_tiers": []}
change = {"default": "fast", "enabled_tiers": ["fast", "flex"]}


def finish(*args):
    global stop
    stop = True


class Fixture(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send_error(self, *args, **kwargs):
        global failed
        failed = True
        super().send_error(*args, **kwargs)

    def handle_settings(self):
        if (self.path != "/v1/organization/projects/proj_demo/service_tier_settings"
                or self.headers.get("Authorization") != "Bearer synthetic-admin-key"):
            self.send_error(403)
            return
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 <= size <= 1024:
                self.send_error(400)
                return
            body = json.loads(self.rfile.read(size)) if size else None
        except ValueError:
            self.send_error(400)
            return
        expected = [("POST", change), ("GET", None)]
        if len(received) >= len(expected) or (self.command, body) != expected[len(received)]:
            self.send_error(400)
            return
        if body:
            settings.update(body)
        received.append(self.command)
        log.write(json.dumps({"method": self.command, "path": self.path, "body": body}) + "\n")
        log.flush()
        response = json.dumps(settings).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(response)))
        self.end_headers()
        self.wfile.write(response)
        self.wfile.flush()

    do_GET = do_POST = handle_settings


with HTTPServer(("127.0.0.1", 0), Fixture) as server, open(sys.argv[2], "x", encoding="utf-8") as log:
    server.timeout = .1
    signal.signal(signal.SIGTERM, finish)
    Path(sys.argv[1]).write_text(f"http://127.0.0.1:{server.server_port}/v1/", encoding="utf-8")
    while not stop:
        server.handle_request()
if failed or received != ["POST", "GET"]:
    raise SystemExit("Incomplete synthetic request sequence.")
