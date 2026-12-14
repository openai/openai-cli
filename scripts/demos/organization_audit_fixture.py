#!/usr/bin/env python3
"""Serve one project with a custom role and no visible resources on loopback."""

import json
import signal
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

project = "/v1/organization/projects/proj_demo/"
storage = {"/v1/files", "/v1/vector_stores"}
pages = {
    project + "api_keys": [],
    project + "users": [{"object": "organization.project.user", "id": "user_lee", "role": "member"}],
    project + "groups": [],
    project + "spend_alerts": [{"object": "project.spend_alert", "id": "alert_demo"}],
    "/v1/projects/proj_demo/users/user_lee/roles": [{
        "id": "role_editor", "resource_type": "api.project", "predefined_role": False,
        "permissions": ["files.write"], "name": "Editor",
    }],
    "/v1/files": [],
    "/v1/vector_stores": [],
}
running = True
requests = []


class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        url = urlsplit(self.path)
        is_storage = url.path in storage
        key = "synthetic-demo-key" if is_storage else "synthetic-admin-key"
        valid = url.path in pages and self.headers.get("Authorization") == "Bearer " + key
        if is_storage:
            valid = valid and self.headers.get("OpenAI-Project") == "proj_demo"
            valid = valid and parse_qs(url.query).get("limit") == ["1"]
        requests.append(self.path if valid else "REJECTED")
        payload = {"object": "list", "data": pages[url.path], "has_more": False} if valid else {}
        body = json.dumps(payload).encode()
        self.send_response(200 if valid else 403)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *_):
        pass


def stop(*_):
    global running
    running = False


if __name__ == "__main__":
    address, log = map(Path, sys.argv[1:])
    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    with HTTPServer(("127.0.0.1", 0), Handler) as server:
        server.timeout = 0.1
        address.write_text(f"http://127.0.0.1:{server.server_port}/v1/")
        while running:
            server.handle_request()
    log.write_text("\n".join(requests) + "\n")
