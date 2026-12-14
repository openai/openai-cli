#!/usr/bin/env python3
"""Serve the same two pages of stored completions to both CLI builds."""

from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import signal
import sys
from urllib.parse import parse_qs, urlsplit


records = [
    {
        "id": f"chatcmpl_demo_{i}",
        "object": "chat.completion",
        "model": "model-demo",
        "created": 1700000000 + i,
        "choices": [{"index": 0, "message": {"role": "assistant", "content": f"Answer {i}"}}],
        "metadata": {"run": "demo"},
        "extra": 9007199254740993,
    }
    for i in range(1, 4)
]


def encode(value):
    return json.dumps(value, separators=(",", ":")).encode()


def stop(*_):
    global stopping
    stopping = True


class Completions(BaseHTTPRequestHandler):
    # A partial request must not hold up fixture shutdown.
    timeout = 2

    def log_message(self, *_):
        pass

    def do_GET(self):
        url = urlsplit(self.path)
        page = len(requests) % 2
        scene = "before" if len(requests) < 2 else "after"
        query = {"limit": ["2"], "model": ["model-demo"]}
        if page:
            query["after"] = [records[1]["id"]]
        if (len(requests) >= 4 or url.path != f"/{scene}/v1/chat/completions"
                or parse_qs(url.query, keep_blank_values=True) != query
                or self.headers.get("Authorization") != "Bearer synthetic-demo-key"):
            self.send_error(400, "Unexpected demo request")
            return
        data = records[2:] if page else records[:2]
        body = encode({"object": "list", "data": data, "has_more": not page, "last_id": data[-1]["id"]})
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)
        self.wfile.flush()
        requests.append(self.path)

    def send_error(self, *args, **kwargs):
        failures.append("unexpected request")
        super().send_error(*args, **kwargs)


if __name__ == "__main__":
    address, output = map(Path, sys.argv[1:])
    requests, failures = [], []
    stopping = False
    signal.signal(signal.SIGTERM, stop)
    signal.signal(signal.SIGINT, stop)
    with HTTPServer(("127.0.0.1", 0), Completions) as server:
        server.timeout = 0.1
        address.write_text(f"http://127.0.0.1:{server.server_port}\n")
        while not stopping:
            server.handle_request()
    (output / "requests.json").write_text(json.dumps(requests, indent=2) + "\n")
    if failures or len(requests) != 4:
        raise SystemExit("Expected exactly two pages per build and no request on retry.")
    (output / "expected.jsonl").write_bytes(b"".join(encode(row) + b"\n" for row in records))
