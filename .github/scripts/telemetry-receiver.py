#!/usr/bin/env python3
"""Test receiver for the e2e telemetry check: accepts POSTed batches on
127.0.0.1:<port> with 202 and prints each body, with its traceparent and
Authorization headers (a dummy CI token), as one JSON line on stdout. Prints "ready" on stderr once it listens."""

import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer


class Receiver(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers.get("Content-Length", "0")))
        print(json.dumps({
            "traceparent": self.headers.get("traceparent"),
            "authorization": self.headers.get("Authorization"),
            "batch": json.loads(body),
        }), flush=True)
        self.send_response(202)
        self.end_headers()

    def log_message(self, *args):
        pass


# Loopback only, for the duration of one CI step: no TLS needed.
server = HTTPServer(("127.0.0.1", int(sys.argv[1])), Receiver)
print("ready", file=sys.stderr, flush=True)
server.serve_forever()
