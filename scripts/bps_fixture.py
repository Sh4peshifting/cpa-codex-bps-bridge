"""Loopback OAuth and WebSocket fixtures used by the real CPA smoke test."""

import base64
import contextlib
import hashlib
import http.server
import json
import os
from pathlib import Path
import secrets
import ssl
import struct
import subprocess
import threading
import time
from urllib.parse import parse_qs

IDENTITY = {"account_id": "account-fixture", "workspace_id": "workspace-fixture",
            "user_id": "user-fixture"}
CLIENT_ID = "client-fixture"
AUDIENCE = "audience-fixture"


def codex_id_token():
    claims = {"https://api.openai.com/auth": {"chatgpt_account_id": IDENTITY["account_id"],
              "chatgpt_user_id": IDENTITY["user_id"], "workspace_id": IDENTITY["workspace_id"]}}
    data = base64.urlsafe_b64encode(json.dumps(claims).encode()).rstrip(b"=").decode()
    return f"fixture.{data}.fixture"


def read_frame(reader):
    first, second = reader.read(2)
    assert first == 0x81 and second & 0x80
    size = second & 0x7F
    if size == 126:
        size = struct.unpack(">H", reader.read(2))[0]
    elif size == 127:
        size = struct.unpack(">Q", reader.read(8))[0]
    assert size < 10000
    mask = reader.read(4)
    return json.loads(bytes(byte ^ mask[i % 4] for i, byte in enumerate(reader.read(size))))


def send_frame(writer, value):
    body = json.dumps(value, separators=(",", ":")).encode()
    assert len(body) < 65536
    prefix = bytes([0x81, len(body)]) if len(body) < 126 else bytes([0x81, 126]) + struct.pack(">H", len(body))
    writer.write(prefix + body)
    writer.flush()


@contextlib.contextmanager
def mock_bps(directory):
    directory = Path(directory)
    tls_cert = directory / "bps-test.crt"
    tls_key = directory / "bps-test.key"
    subprocess.run([
        "openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
        "-subj", "/CN=127.0.0.1", "-addext", "subjectAltName=IP:127.0.0.1",
        "-keyout", str(tls_key), "-out", str(tls_cert),
    ], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    token, device_code = secrets.token_urlsafe(32), secrets.token_urlsafe(16)
    requests = []
    mismatch = threading.Event()

    class Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, *_args):
            pass

        def do_POST(self):
            form = parse_qs(self.rfile.read(int(self.headers["Content-Length"])).decode())
            assert form.get("client_id") == [CLIENT_ID]
            if self.path == "/device":
                obj = {"device_code": device_code, "user_code": "TEST-CODE",
                       "verification_uri": f"https://127.0.0.1:{self.server.server_port}/verify",
                       "expires_in": 60, "interval": 1}
            elif self.path == "/token":
                assert form.get("device_code") == [device_code]
                obj = {"access_token": token, "token_type": "Bearer", "expires_in": 60}
            elif self.path == "/introspect":
                assert form == {"client_id": [CLIENT_ID], "token": [token]}
                identity = {**IDENTITY, "workspace_id": "other"} if mismatch.is_set() else IDENTITY
                obj = {"active": True, "client_id": CLIENT_ID, "aud": [AUDIENCE],
                       "sub": "issuer-fixture", "exp": int(time.time()) + 60, **identity}
            else:
                self.send_error(404)
                return
            data = json.dumps(obj).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            assert self.path == "/responses" and self.headers["Authorization"] == f"Bearer {token}"
            assert self.headers["Chatgpt-Account-Id"] == IDENTITY["account_id"]
            assert self.headers["Sec-WebSocket-Protocol"] == "responses"
            assert not self.headers.get("Cookie") and not self.headers.get("Origin")
            key = self.headers["Sec-WebSocket-Key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
            accept = base64.b64encode(hashlib.sha1(key.encode()).digest()).decode()
            self.send_response(101)
            self.send_header("Connection", "Upgrade")
            self.send_header("Upgrade", "websocket")
            self.send_header("Sec-WebSocket-Accept", accept)
            self.send_header("Sec-WebSocket-Protocol", "responses")
            self.end_headers()
            frame = read_frame(self.rfile)
            assert frame["model"] == "fixture" and frame["type"] == "response.create"
            requests.append(frame)
            response = {"id": "resp_bps_fixture", "object": "response", "model": "fixture",
                        "status": "completed", "output": [{"type": "message", "role": "assistant",
                        "content": [{"type": "output_text", "text": "bps-stream-fixture"}]}]}
            send_frame(self.wfile, {"type": "basispoints.response.heartbeat"})
            send_frame(self.wfile, {"type": "response.output_text.delta", "delta": "bps-stream-fixture"})
            send_frame(self.wfile, {"type": "response.completed", "response": response})
            self.close_connection = True

    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(tls_cert, tls_key)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        previous = os.environ.get("SSL_CERT_FILE")
        os.environ["SSL_CERT_FILE"] = str(tls_cert)
        origin = f"127.0.0.1:{server.server_port}"
        try:
            yield origin, requests, mismatch
        finally:
            if previous is None:
                del os.environ["SSL_CERT_FILE"]
            else:
                os.environ["SSL_CERT_FILE"] = previous
            server.shutdown()
            thread.join()
