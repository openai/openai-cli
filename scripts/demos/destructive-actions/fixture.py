#!/usr/bin/env python3
"""Serve one synthetic skill deletion on loopback."""

import json
import signal
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path

address, requests = map(Path, sys.argv[1:])
path = "/v1/skills/skill_demo"
payload = json.dumps({"id": "skill_demo", "object": "skill.deleted", "deleted": True}).encode()


class Handler(BaseHTTPRequestHandler):
    def do_DELETE(self):
        with requests.open("a") as log:
            print(self.path, file=log)
        if self.path != path:
            self.send_error(404)
            return
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *_):
        pass


def stop(*_):
    raise SystemExit(0)


requests.touch()
signal.signal(signal.SIGTERM, stop)
with HTTPServer(("127.0.0.1", 0), Handler) as server:
    address.write_text(f"http://127.0.0.1:{server.server_port}/v1")
    server.serve_forever()
