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


def demo_pages(filters):
    if filters:
        for row, timestamp in zip(records, [1767225599, 1767225600, 1767312000]):
            row["created"] = timestamp
        records[2]["choices"][0]["message"].update(
            content="Order shipped",
            tool_calls=[{"id": "call_demo", "type": "function",
                         "function": {"name": "lookup_order", "arguments": '{"order":"A123"}'}}],
        )
    query = {"limit": ["2"], "model": ["model-demo"]}
    scenes = ("before", "after", "without") if filters else ("before", "after")
    for scene in scenes:
        path = f"/{scene}/v1/chat/completions"
        yield path, query, records[:2], True
        yield path, {**query, "after": [records[1]["id"]]}, records[2:], False
        if filters and scene == "after":
            path += "/chatcmpl_demo_3/messages"
            yield path, {}, [{"id": "m1", "role": "system", "content": "Check the order."}], True
            yield path, {"after": ["m1"]}, [{"id": "m2", "role": "user", "content": "Where is my tracking link?"}], False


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
        if len(requests) >= len(pages):
            self.send_error(400, "Unexpected extra request")
            return
        path, query, data, more = pages[len(requests)]
        if (url.path != path
                or parse_qs(url.query, keep_blank_values=True) != query
                or self.headers.get("Authorization") != "Bearer synthetic-demo-key"):
            self.send_error(400, "Unexpected demo request")
            return
        body = encode({"object": "list", "data": data, "has_more": more, "last_id": data[-1]["id"]})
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
    address, output = map(Path, sys.argv[1:3])
    filters = sys.argv[3:] == ["--filters"]
    pages = list(demo_pages(filters))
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
    if failures or len(requests) != len(pages):
        raise SystemExit("The requests did not match the expected pages.")
    (output / "expected.jsonl").write_bytes(b"".join(encode(row) + b"\n" for row in records))
    if filters:
        (output / "matching.jsonl").write_bytes(encode(records[2]) + b"\n")
        (output / "without.jsonl").write_bytes(b"".join(encode(row) + b"\n" for row in records[:2]))
