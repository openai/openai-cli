#!/usr/bin/env python3
"""Synthetic speech fixture. No remote service or real audio is used."""

import base64
import hashlib
import http.server
import json
import math
from pathlib import Path
import select
import signal
import socket
import struct
import sys
import threading

MODEL = "gpt-realtime-2.1-mini"
TEXT = "Hello from the audio workbench.\nThis clip is synthetic."
INSTRUCTIONS = "Read clearly. Keep @literal and \\@literal unchanged."
DEFAULT_INSTRUCTIONS = "Speak warmly and clearly."
AUDITION = "Hello. This is a preview of this voice."
FAILURE_REQUEST_ID = "req_audio_demo_401"
FAILURE_CANARIES = ("SYNTHETIC_API_MESSAGE_CANARY", "sk-synthetic-do-not-print",
                    "synthetic-query-canary", "/synthetic/private-audio.wav")
AUTH_FAILURE = json.dumps({"error": {
    "message": ("SYNTHETIC_API_MESSAGE_CANARY sk-synthetic-do-not-print "
                "/synthetic/private-audio.wav "
                "https://example.invalid/private?token=synthetic-query-canary\n"
                "\x1b[2JUntrusted response text must never become terminal output."),
    "type": "authentication_error", "code": "invalid_api_key", "param": None,
}}).encode()
RATE = 24000
FRAMES = RATE * 2


def pcm_bytes():
    result = bytearray()
    amplitudes = (.08, .18, .36, .72, .95, .55, .25, .10)
    for frame in range(FRAMES):
        amplitude = amplitudes[frame // (RATE // 4)]
        sample = round(32767 * amplitude * math.sin(2 * math.pi * 440 * frame / RATE))
        result.extend(struct.pack("<h", sample))
    return bytes(result)


PCM = pcm_bytes()
WAV = (b"RIFF" + struct.pack("<I", 36 + len(PCM)) + b"WAVEfmt " +
       struct.pack("<IHHIIHH", 16, 1, 1, RATE, RATE * 2, 2, 16) +
       b"data" + struct.pack("<I", len(PCM)) + PCM)


class SpeechFixture(http.server.ThreadingHTTPServer):
    daemon_threads = False

    def __init__(self, log=None, partial=False, auth_failure=False):
        super().__init__(("127.0.0.1", 0), SpeechHandler)
        self.records, self.failures = [], []
        self.lock, self.log = threading.Lock(), log
        self.partial = partial
        self.auth_failure_pending = bool(auth_failure)
        self.partial_ready = threading.Event()
        self.partial_release = threading.Event()
        self.partial_closed = threading.Event()
        self.partial_done = threading.Event()
        self.partial_bytes = 0
        self.handler_threads = set()

    def process_request_thread(self, request, client_address):
        with self.lock:
            self.handler_threads.add(threading.current_thread())
        try:
            super().process_request_thread(request, client_address)
        finally:
            if self.partial:
                self.partial_done.set()

    @property
    def endpoint(self):
        return f"http://127.0.0.1:{self.server_port}/v1"

    def record(self, value):
        with self.lock:
            self.records.append(value)
            if self.log is not None:
                self.log.write(json.dumps(value, ensure_ascii=False) + "\n")
                self.log.flush()

    def claim_auth_failure(self):
        with self.lock:
            fail = self.auth_failure_pending
            self.auth_failure_pending = False
            return fail

    def queue_auth_failure(self):
        with self.lock:
            if self.auth_failure_pending:
                raise ValueError("Synthetic authentication failure is already pending")
            self.auth_failure_pending = True


class SpeechHandler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *_):
        pass

    def setup(self):
        self.request.settimeout(5)
        super().setup()

    protocol_version = "HTTP/1.1"

    def read_event(self, expected):
        # The CLI sends one masked text frame per synthetic event.
        opcode, size = struct.unpack("BB", self.rfile.read(2))
        if opcode != 0x81 or not size & 0x80:
            raise ValueError("expected a masked text frame")
        size &= 127
        if size == 126:
            size, = struct.unpack("!H", self.rfile.read(2))
        elif size == 127:
            raise ValueError("oversized demo event")
        mask = self.rfile.read(4)
        data = self.rfile.read(size)
        if len(mask) != 4 or len(data) != size:
            raise ValueError("truncated demo event")
        event = json.loads(bytes(b ^ mask[i % 4] for i, b in enumerate(data)))
        if event["type"] != expected:
            raise ValueError("unexpected demo event")
        return event

    def send_event(self, kind, **fields):
        data = json.dumps({"type": kind, **fields}).encode()
        size = len(data)
        header = bytes([0x81, size]) if size < 126 else struct.pack("!BBH", 0x81, 126, size)
        self.wfile.write(header + data)

    def do_GET(self):
        self.close_connection = True
        try:
            if (self.path != "/v1/realtime?model=" + MODEL or
                    self.headers.get("Authorization") != "Bearer synthetic-demo-key" or
                    self.headers.get("Upgrade", "").lower() != "websocket"):
                raise ValueError("unexpected Realtime request")
            if self.server.claim_auth_failure():
                self.server.record({"method": "GET", "path": self.path, "response_status": 401,
                                    "request_id": FAILURE_REQUEST_ID})
                self.send_response(401)
                self.send_header("Content-Type", "application/json")
                self.send_header("Content-Length", str(len(AUTH_FAILURE)))
                self.send_header("X-Request-ID", FAILURE_REQUEST_ID)
                self.end_headers()
                self.wfile.write(AUTH_FAILURE)
                return
            key = self.headers["Sec-WebSocket-Key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
            self.send_response(101)
            self.send_header("Upgrade", "websocket")
            self.send_header("Connection", "Upgrade")
            self.send_header("Sec-WebSocket-Accept", base64.b64encode(hashlib.sha1(key.encode()).digest()).decode())
            self.end_headers()
            self.send_event("session.created", session={"type": "realtime"})
            output = self.read_event("session.update")["session"]["audio"]["output"]
            if (output["format"] != {"type": "audio/pcm", "rate": RATE} or
                    output["voice"] not in ("coral", "ash", "ballad") or output["speed"] not in (1, 1.25)):
                raise ValueError("unexpected audio settings")
            self.send_event("session.updated", session={"type": "realtime"})
            request = self.read_event("response.create")["response"]
            text = request["input"][0]["content"][0]["text"]
            instructions = request["instructions"].partition("\nVoice instructions: ")[2]
            if text not in (TEXT, AUDITION) or instructions not in ("", INSTRUCTIONS, DEFAULT_INSTRUCTIONS):
                raise ValueError("expected synthetic text and instructions")
            body = {"input": text, "instructions": instructions, "model": MODEL,
                    "voice": output["voice"], "speed": output["speed"]}
            self.server.record({"method": "GET", "path": self.path, "body": body,
                                "response_bytes": len(PCM), "response_sha256": hashlib.sha256(PCM).hexdigest(),
                                "frames": FRAMES, "sample_rate": RATE, "duration_seconds": 2})
            self.send_event("response.created", response={"id": "demo", "status": "in_progress"})
            for start in range(0, len(PCM), 2048):
                chunk = PCM[start:start + 2048]
                self.send_event("response.output_audio.delta", response_id="demo",
                                delta=base64.b64encode(chunk).decode())
                if self.server.partial:
                    self.server.partial_bytes = len(chunk)
                    self.server.partial_ready.set()
                    while not self.server.partial_release.is_set():
                        if select.select([self.connection], [], [], .05)[0]:
                            if self.connection.recv(1, socket.MSG_PEEK) in (b"", b"\x88"):
                                self.server.partial_closed.set()
                                return
                            raise ValueError("unexpected data during partial response")
                    return
            self.send_event("response.output_audio.done", response_id="demo")
            self.send_event("response.done", response={"id": "demo", "status": "completed"})
        except (BrokenPipeError, ConnectionResetError):
            if self.server.partial_ready.is_set():
                self.server.partial_closed.set()
            else:
                self.server.failures.append("Client disconnected during speech")
        except (ValueError, KeyError, IndexError, TypeError, struct.error, OSError):
            self.server.failures.append("Synthetic Realtime speech request validation failed")


def main():
    if len(sys.argv) != 3:
        raise SystemExit("usage: fixture.py ADDRESS_FILE REQUEST_LOG")
    stopped = threading.Event()
    with open(sys.argv[2], "x", encoding="utf-8") as log:
        server = SpeechFixture(log)
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            Path(sys.argv[1]).write_text(server.endpoint, encoding="utf-8")
            for number in (signal.SIGINT, signal.SIGTERM):
                signal.signal(number, lambda *_: stopped.set())
            stopped.wait()
        finally:
            server.partial_release.set()
            server.shutdown()
            server.server_close()
            worker.join(5)
        if server.failures:
            raise SystemExit("Synthetic fixture validation failed")


if __name__ == "__main__":
    main()
