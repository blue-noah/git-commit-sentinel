#!/usr/bin/env python3
"""Test receiver for the e2e telemetry check: accepts POSTed batches on
127.0.0.1:<port> with 202 and appends each body, with its traceparent
header, as one line to <out-file>. <out-file>.ready appears once it listens."""

import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer


class Receiver(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        record = {"traceparent": self.headers.get("traceparent"), "batch": json.loads(body)}
        with open(sys.argv[2], "a", encoding="utf-8") as out:
            out.write(json.dumps(record) + "\n")
        self.send_response(202)
        self.end_headers()

    def log_message(self, *args):
        pass


server = HTTPServer(("127.0.0.1", int(sys.argv[1])), Receiver)
open(sys.argv[2] + ".ready", "w").close()
server.serve_forever()
