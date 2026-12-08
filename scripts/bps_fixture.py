"""Loopback OAuth and WebSocket fixtures used by the real CPA smoke test."""

import base64
import contextlib
import hashlib
import html
import http.server
import json
from pathlib import Path
import secrets
import ssl
import struct
import subprocess
import threading
import time
from urllib.parse import parse_qs, urlencode, urlsplit

IDENTITY = {"account_id": "account-fixture", "workspace_id": "workspace-fixture",
            "user_id": "user-fixture"}
CLIENT_ID = "client-fixture"
AUDIENCE = "audience-fixture"


def base64url(value):
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode()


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
def mock_bps(directory, *, signed=False, reference=False):
    directory = Path(directory)
    tls_cert = directory / "bps-test.crt"
    tls_key = directory / "bps-test.key"
    tls_config = directory / "openssl.cnf"
    tls_config.write_text(
        "[req]\ndistinguished_name=dn\nx509_extensions=local\nprompt=no\n"
        "[dn]\nCN=127.0.0.1\n[local]\nsubjectAltName=IP:127.0.0.1\n"
        "basicConstraints=critical,CA:true\n",
        encoding="utf-8",
    )
    subprocess.run([
        "openssl", "req", "-x509", "-nodes", "-newkey", "rsa:2048", "-days", "1",
        "-config", str(tls_config),
        "-keyout", str(tls_key), "-out", str(tls_cert),
    ], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    token, device_code = secrets.token_urlsafe(32), secrets.token_urlsafe(16)
    requests = []
    mismatch = threading.Event()
    canceled = threading.Event()
    approved = threading.Event()
    rate_limited = threading.Event()
    exchange_limited = threading.Event()
    handshakes = 0
    browser_grants = {}
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).decode().rstrip("=")
    grant = secrets.token_urlsafe(24)
    browser_oauth = signed or reference
    accepted_tokens = set() if browser_oauth else {token}
    failures = iter(("signature", "audience", "expired", "account") if signed else ())
    if signed:
        other_key = directory / "untrusted-test.key"
        subprocess.run(["openssl", "genrsa", "-out", str(other_key), "2048"],
                       check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        raw_modulus = subprocess.check_output(["openssl", "rsa", "-in", str(tls_key), "-noout", "-modulus"])
        modulus = base64url(bytes.fromhex(raw_modulus.decode().strip().split("=")[1]))

    def access_token(issuer):
        if not browser_oauth:
            return token
        fault = next(failures, "")
        auth = {"chatgpt_account_id": IDENTITY["account_id"], "chatgpt_user_id": IDENTITY["user_id"],
                "workspace_id": "wrong-workspace" if fault == "account" else IDENTITY["workspace_id"]}
        claims = {"iss": issuer, "client_id": CLIENT_ID, "sub": IDENTITY["user_id"],
                  "aud": ["wrong-audience" if fault == "audience" else AUDIENCE],
                  "exp": int(time.time()) + (-60 if fault == "expired" else 180), "https://api.openai.com/auth": auth}
        header = {"alg": "RS256", "kid": "test-signing-key"}
        data = ".".join(base64url(json.dumps(part).encode()) for part in (header, claims))
        signature = base64url(subprocess.check_output(["openssl", "dgst", "-sha256", "-sign",
                    str(other_key if fault == "signature" else tls_key)], input=data.encode())) if signed else "fixture"
        jwt = f"{data}.{signature}"
        if not fault:
            accepted_tokens.add(jwt)
        return jwt

    class Handler(http.server.BaseHTTPRequestHandler):
        protocol_version = "HTTP/1.1"

        def log_message(self, *_args):
            pass

        def do_POST(self):
            body = self.rfile.read(int(self.headers["Content-Length"])).decode()
            if browser_oauth and self.path == "/verify":
                assert parse_qs(body) == {"code": ["TEST-CODE"]}
                approved.set()
                self.send_html("<p>Test account authorized</p>")
                return
            if self.path in ("/device", "/poll"):
                fields = json.loads(body)
                assert fields["client_id"] == CLIENT_ID
                if self.path == "/device":
                    assert fields == {"client_id": CLIENT_ID}
                    approved.clear()
                    obj = {"device_auth_id": device_code, "user_code": "TEST-CODE", "interval": "1"}
                    if browser_oauth:
                        obj["usercode"] = obj.pop("user_code")
                else:
                    assert fields == {"client_id": CLIENT_ID, "device_auth_id": device_code, "user_code": "TEST-CODE"}
                    if browser_oauth and not approved.is_set():
                        self.send_json({"error": {"error_code": "deviceauth_authorization_pending"}}, 403)
                        return
                    if signed and not rate_limited.is_set():
                        rate_limited.set()
                        self.send_payload(b"", "text/plain", 429)
                        return
                    obj = {"authorization_code": grant, "code_verifier": verifier, "code_challenge": challenge}
                self.send_json(obj)
                return
            form = parse_qs(body)
            assert form.get("client_id") == [CLIENT_ID]
            if self.path == "/token?unified=true":
                assert form == {"grant_type": ["authorization_code"], "code": [grant],
                                "client_id": [CLIENT_ID], "code_verifier": [verifier],
                                "redirect_uri": [f"https://127.0.0.1:{self.server.server_port}/callback"]}
                if signed and not exchange_limited.is_set():
                    exchange_limited.set()
                    self.send_json({"error_code": "slow_down"}, 429)
                    return
                issuer = f"https://127.0.0.1:{self.server.server_port}"
                obj = {"access_token": access_token(issuer), "token_type": "Bearer", "expires_in": 60}
            elif self.path == "/introspect":
                assert form == {"client_id": [CLIENT_ID], "token": [token]}
                identity = {**IDENTITY, "workspace_id": "other"} if mismatch.is_set() else IDENTITY
                obj = {"active": True, "client_id": CLIENT_ID, "aud": [AUDIENCE],
                       "sub": "issuer-fixture", "exp": int(time.time()) + 60, **identity}
            elif self.path == "/browser-token":
                assert set(form) == {"grant_type", "client_id", "redirect_uri", "code", "code_verifier"}
                assert form["grant_type"] == ["authorization_code"]
                redirect, expected = browser_grants.pop(form["code"][0])
                assert form["redirect_uri"] == [redirect]
                assert base64url(hashlib.sha256(form["code_verifier"][0].encode()).digest()) == expected
                obj = {"access_token": token, "token_type": "Bearer", "expires_in": 60}
            else:
                self.send_error(404)
                return
            self.send_json(obj)

        def send_json(self, obj, status=200):
            self.send_payload(json.dumps(obj).encode(), "application/json", status)

        def send_html(self, html):
            self.send_payload(f"<!doctype html><title>BPS Test Authorization</title>{html}".encode(), "text/html", 200)

        def send_payload(self, data, content_type, status):
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

        def do_GET(self):
            nonlocal handshakes
            if urlsplit(self.path).path == "/authorize":
                query = parse_qs(urlsplit(self.path).query)
                if query.get("confirm") == ["yes"]:
                    query.pop("confirm")
                    redirect = query["redirect_uri"][0]
                    grant = secrets.token_urlsafe(24)
                    browser_grants[grant] = (redirect, query["code_challenge"][0])
                    self.send_response(302)
                    self.send_header("Location", redirect + "?" + urlencode({"state": query["state"][0], "code": grant}))
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                assert set(query) == {"client_id", "redirect_uri", "response_type", "scope", "state", "code_challenge",
                                      "code_challenge_method"}
                assert query["client_id"] == [CLIENT_ID] and query["response_type"] == ["code"]
                assert query["code_challenge_method"] == ["S256"] and len(query["code_challenge"][0]) == 43
                callback = urlsplit(query["redirect_uri"][0])
                assert callback.scheme == "https" and callback.hostname == "127.0.0.1"
                assert callback.path == "/v0/resource/plugins/cpa-codex-bps-bridge/oauth-callback.html"
                approval = html.escape("/authorize?" + urlencode({**query, "confirm": ["yes"]}, doseq=True))
                self.send_html(f'<a href="{approval}">Confirm browser authorization</a>')
                return
            if browser_oauth and self.path == "/verify":
                self.send_html('<form method="post"><label>Device code <input name="code"></label>'
                               '<button>Authorize test account</button></form>')
                return
            if signed and self.path == "/jwks":
                assert not self.headers.get("Authorization")
                self.send_json({"keys": [{"kid": "test-signing-key", "kty": "RSA", "use": "sig", "alg": "RS256",
                                          "n": modulus, "e": "AQAB"}]})
                return
            if self.path != "/responses":
                self.send_error(404)
                return
            assert any(self.headers.get("Authorization") == f"Bearer {value}" for value in accepted_tokens)
            assert self.headers["Chatgpt-Account-Id"] == IDENTITY["account_id"]
            assert self.headers["Sec-WebSocket-Protocol"] == "responses"
            assert not self.headers.get("Cookie") and not self.headers.get("Origin")
            handshakes += 1
            if not browser_oauth and handshakes == 1:
                self.send_payload(b"", "text/plain", 503)
                return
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
            prompt = [item["content"][0]["text"] for item in frame["input"] if item.get("role") == "user"][-1]
            if prompt == "cancellation fixture":
                send_frame(self.wfile, {"type": "response.output_text.delta", "delta": "cancel-ready"})
                self.connection.settimeout(10)
                try:
                    data = self.rfile.read(1)
                    if not data:
                        canceled.set()
                except (ConnectionError, ssl.SSLEOFError):
                    canceled.set()
                self.close_connection = True
                return
            response = {"id": "resp_bps_fixture", "object": "response", "model": "fixture", "created_at": 1770000000,
                        "status": "completed", "output": [{"type": "message", "role": "assistant", "status": "completed",
                        "id": "msg_fixture", "content": [{"type": "output_text", "text": "bps-stream-fixture",
                                                         "annotations": []}]}]}
            if prompt == "websocket continuation":
                assert [item["role"] for item in frame["input"]] == ["user", "assistant", "user"], frame
                assert frame["input"][1]["content"][0]["text"] == "bps-stream-fixture"
            if prompt == "image fixture":
                assert frame["input"][-1]["content"][1] == {
                    "type": "input_image", "image_url": "https://images.example/fixture.png", "detail": "high"}
            if prompt == "encrypted history fixture":
                assert frame["input"][0] == {"type": "reasoning", "summary": [], "encrypted_content": "opaque-fixture"}
            if prompt == "reasoning fixture":
                assert "include" not in frame
                reasoning = {"type": "reasoning", "id": "rs_fixture", "summary": [], "encrypted_content": "opaque-fixture"}
                response["output"].insert(0, reasoning)
                send_frame(self.wfile, {"type": "response.output_item.done", "output_index": 0, "item": reasoning})
            if prompt == "failure fixture":
                send_frame(self.wfile, {"type": "response.failed", "status": 502})
                self.close_connection = True
                return
            if prompt == "empty fixture":
                send_frame(self.wfile, {"type": "response.completed", "response": {**response, "output": []}})
                self.close_connection = True
                return
            if prompt in ("custom tool fixture", "namespace fixture"):
                catalog = frame["input"][0]["content"][0]["text"]
                assert '"name":"demo"' in catalog and '"name":"lookup"' in catalog and "tools" not in frame
                raw = "line one\nline two"
                outer = {"summary": "codex2api.custom/demo.lookup", "code": raw} if prompt == "custom tool fixture" else {
                    "code": json.dumps({"name": "demo.lookup", "arguments": {"key": "example"}})}
                prior = [item for item in frame["input"] if item["type"] == "function_call"]
                if prior:
                    assert len(prior) == 1 and frame["input"][-1]["output"] == "tool result"
                    assert frame["input"][-1]["type"] == "function_call_output"
                    assert frame["input"][-1]["call_id"] == prior[0]["call_id"] == "call_fixture"
                    encoded = json.loads(prior[0]["arguments"])
                    if prompt == "custom tool fixture":
                        assert encoded["code"] == raw and encoded["summary"] == outer["summary"]
                    else:
                        assert json.loads(encoded["code"]) == json.loads(outer["code"])
                else:
                    response["output"] = [{"type": "function_call", "id": "fc_fixture", "call_id": "call_fixture",
                                           "status": "completed", "name": "run_officejs", "arguments": json.dumps(outer)}]
                    send_frame(self.wfile, {"type": "response.completed", "response": response})
                    self.close_connection = True
                    return
            if prompt in ("function fixture", "invalid function fixture"):
                catalog = frame["input"][0]["content"][0]["text"]
                assert '"name":"lookup"' in catalog and "tools" not in frame
                calls = [item for item in frame["input"] if item["type"] == "function_call"]
                if calls:
                    [call] = calls
                    assert call["name"] == "run_officejs" and call["call_id"] == "call_fixture"
                    assert json.loads(json.loads(call["arguments"])["code"]) == {"name": "lookup", "arguments": {"key": "example"}}
                    result = frame["input"][-1]
                    assert result["type"] == "function_call_output" and result["call_id"] == call["call_id"]
                    assert result["output"] == "lookup result"
                    response["output"][0]["content"][0]["text"] = "used lookup result"
                else:
                    name = "lookup" if prompt == "function fixture" else "undeclared"
                    args = json.dumps({"code": json.dumps({"name": name, "arguments": {"key": "example"}})})
                    native = {"type": "function_call", "id": "fc_fixture", "call_id": "call_fixture",
                              "status": "completed", "name": "run_officejs", "arguments": args}
                    response["output"] = [native]
                    if name == "lookup":
                        send_frame(self.wfile, {"type": "response.output_item.added", "output_index": 0,
                                               "item": {**native, "arguments": "", "status": "in_progress"}})
                        send_frame(self.wfile, {"type": "response.function_call_arguments.delta", "output_index": 0,
                                               "item_id": native["id"], "delta": args})
                        send_frame(self.wfile, {"type": "response.output_item.done", "output_index": 0, "item": native})
                send_frame(self.wfile, {"type": "response.completed", "response": response})
                self.close_connection = True
                return
            if prompt in ("valid json fixture", "invalid json fixture", "different json fixture"):
                assert "Return exactly one JSON object" in frame["input"][0]["content"][0]["text"]
                response["output"][0]["content"][0]["text"] = ('{"ok":true}' if prompt != "invalid json fixture" else '{"ok":7}')
            send_frame(self.wfile, {"type": "basispoints.response.heartbeat"})
            send_frame(self.wfile, {"type": "response.created", "response": {**response, "status": "in_progress", "output": []}})
            delta = response["output"][-1]["content"][0]["text"]
            if prompt == "different json fixture":
                delta = '{"ok":false}'
            send_frame(self.wfile, {"type": "response.output_text.delta", "delta": delta, "item_id": "msg_fixture",
                                    "output_index": len(response["output"]) - 1, "content_index": 0})
            send_frame(self.wfile, {"type": "response.completed", "response": response})
            self.close_connection = True

    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(tls_cert, tls_key)
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        origin = f"127.0.0.1:{server.server_port}"
        try:
            yield origin, requests, mismatch, tls_cert, canceled
        finally:
            server.shutdown()
            thread.join()
