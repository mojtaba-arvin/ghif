#!/usr/bin/env python3
"""E2E-only fault proxy for real VoxPipe Consumer API requests.

It forwards the first successful ingestion-create request to VoxPipe and drops
that response, returns one retryable 503 without forwarding the next create,
then forwards subsequent requests. This exercises ambiguous-create recovery,
worker retry, and VoxPipe idempotency without replacing the real provider.
"""

from __future__ import annotations

import http.client
import json
import os
import socket
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

UPSTREAM_HOST = os.environ.get("VOXPIPE_UPSTREAM_HOST", "voxpipe-api")
UPSTREAM_PORT = int(os.environ.get("VOXPIPE_UPSTREAM_PORT", "8080"))
DROP_FIRST_CREATE_RESPONSE = os.environ.get("VOXPIPE_DROP_FIRST_CREATE_RESPONSE", "1") == "1"
CREATE_PATH = "/v1/ingestions"
HOP_BY_HOP_HEADERS = {
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "te",
    "trailer",
    "transfer-encoding",
    "upgrade",
    "content-length",
    "host",
}

state = {
    "create_requests": 0,
    "upstream_create_requests": 0,
    "create_response_dropped": False,
    "retryable_503_responses": 0,
    "idempotency_key": None,
    "idempotency_key_stable": True,
}
state_lock = threading.Lock()


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, _format: str, *_args: object) -> None:
        # Never log authorization headers, request bodies, or idempotency keys.
        return

    def do_GET(self) -> None:
        self._proxy()

    def do_POST(self) -> None:
        self._proxy()

    def do_PUT(self) -> None:
        self._proxy()

    def do_PATCH(self) -> None:
        self._proxy()

    def do_DELETE(self) -> None:
        self._proxy()

    def do_HEAD(self) -> None:
        self._proxy()

    def _send_json(self, status: int, payload: dict[str, object]) -> None:
        body = json.dumps(payload, sort_keys=True).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)
        self.close_connection = True

    def _proxy(self) -> None:
        if self.command == "GET" and self.path == "/__test__/status":
            with state_lock:
                snapshot = {
                    "create_requests": state["create_requests"],
                    "upstream_create_requests": state["upstream_create_requests"],
                    "create_response_dropped": state["create_response_dropped"],
                    "retryable_503_responses": state["retryable_503_responses"],
                    "idempotency_key_stable": state["idempotency_key_stable"],
                }
            self._send_json(200, snapshot)
            return

        is_create = self.command == "POST" and self.path.split("?", 1)[0] == CREATE_PATH
        create_action = "forward"
        if is_create:
            key = self.headers.get("Idempotency-Key", "")
            with state_lock:
                state["create_requests"] += 1
                if not key:
                    state["idempotency_key_stable"] = False
                elif state["idempotency_key"] is None:
                    state["idempotency_key"] = key
                elif key != state["idempotency_key"]:
                    state["idempotency_key_stable"] = False

                if DROP_FIRST_CREATE_RESPONSE and not state["create_response_dropped"]:
                    create_action = "forward_then_drop"
                elif state["retryable_503_responses"] == 0:
                    state["retryable_503_responses"] += 1
                    create_action = "return_503"

        if create_action == "return_503":
            self._send_json(503, {"error": "temporary_e2e_retry"})
            return

        try:
            content_length = int(self.headers.get("Content-Length", "0"))
            request_body = self.rfile.read(content_length) if content_length else None
            request_headers = {
                name: value
                for name, value in self.headers.items()
                if name.lower() not in HOP_BY_HOP_HEADERS
            }
            request_headers["Connection"] = "close"
            if request_body is not None:
                request_headers["Content-Length"] = str(len(request_body))

            upstream = http.client.HTTPConnection(UPSTREAM_HOST, UPSTREAM_PORT, timeout=90)
            upstream.request(self.command, self.path, body=request_body, headers=request_headers)
            response = upstream.getresponse()
            response_body = response.read()
            response_status = response.status
            response_headers = response.getheaders()
            upstream.close()
        except (OSError, http.client.HTTPException) as error:
            self._send_json(502, {"error": "upstream_unavailable", "type": type(error).__name__})
            return

        if is_create:
            with state_lock:
                state["upstream_create_requests"] += 1
                should_drop = create_action == "forward_then_drop" and response_status in (200, 201, 202)
                if should_drop:
                    state["create_response_dropped"] = True
            if should_drop:
                self.close_connection = True
                try:
                    self.connection.shutdown(socket.SHUT_RDWR)
                except OSError:
                    pass
                self.connection.close()
                return

        self.send_response(response_status)
        for name, value in response_headers:
            if name.lower() not in HOP_BY_HOP_HEADERS:
                self.send_header(name, value)
        self.send_header("Content-Length", str(len(response_body)))
        self.send_header("Connection", "close")
        self.end_headers()
        if self.command != "HEAD" and response_body:
            self.wfile.write(response_body)
        self.close_connection = True


class Server(ThreadingHTTPServer):
    allow_reuse_address = True
    daemon_threads = True


if __name__ == "__main__":
    Server(("0.0.0.0", 8080), Handler).serve_forever()
