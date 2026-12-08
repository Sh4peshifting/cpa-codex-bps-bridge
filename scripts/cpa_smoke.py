#!/usr/bin/env python3
"""Exercise the plugin in a real CPA process, with only synthetic local accounts."""

import argparse
import base64
import contextlib
import http.client
import http.server
import json
import os
from pathlib import Path
from urllib.parse import parse_qs, urlencode, urlsplit
import secrets
import shutil
import socket
import ssl
import struct
import subprocess
import tempfile
import threading
import time
import urllib.error
import urllib.request

from bps_fixture import BROWSER_REDIRECT, IDENTITY, SECOND_IDENTITY, NATIVE_ACCESS, codex_id_token, mock_bps

PLUGIN = "cpa-codex-bps-bridge"
MANAGEMENT = f"/v0/management/plugins/{PLUGIN}"
RESOURCE = f"/v0/resource/plugins/{PLUGIN}/index.html"
CPA_RELEASE = "8.1.18"


def request(base, path, *, key=None, method="GET", body=None, tls_cafile=None):
    headers = {"Accept": "application/json"}
    if key:
        headers["Authorization"] = f"Bearer {key}"
    data = None
    if body is not None:
        headers["Content-Type"] = "application/json"
        data = json.dumps(body).encode()
    req = urllib.request.Request(base + path, headers=headers, method=method, data=data)
    try:
        context = ssl.create_default_context(cafile=str(tls_cafile)) if tls_cafile else None
        response = urllib.request.urlopen(req, timeout=4, context=context)
    except urllib.error.HTTPError as error:
        response = error
    with response:
        payload = response.read()
        if response.headers.get_content_type() == "application/json":
            payload = json.loads(payload)
        return response.status, payload, response.headers


def eventually(check):
    cutoff = time.monotonic() + 25
    while True:
        try:
            return check()
        except (AssertionError, OSError, http.client.HTTPException):
            if time.monotonic() >= cutoff:
                raise
            time.sleep(0.25)


@contextlib.contextmanager
def mock_codex():
    upstream_key = secrets.token_urlsafe(24)
    handled = []

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_args):
            pass

        def do_POST(self):
            payload = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if (self.path != "/responses" or payload.get("model") != "gpt-5.2"
                    or self.headers.get("Authorization") != f"Bearer {upstream_key}"):
                self.send_error(400)
                return
            handled.append(payload["model"])
            output = {"type": "message", "role": "assistant", "id": "msg_fixture",
                      "status": "completed", "content": [{
                          "type": "output_text", "text": "native-stream-fixture", "annotations": []
                      }]}
            response = {"id": "resp_fixture", "object": "response", "model": "gpt-5.2",
                        "status": "completed", "output": [output],
                        "usage": {"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}
            events = [
                {"type": "response.created", "response": {**response, "output": [], "status": "in_progress"}},
                {"type": "response.output_text.delta", "item_id": "msg_fixture",
                 "output_index": 0, "content_index": 0, "delta": "native-stream-fixture"},
                {"type": "response.completed", "response": response},
            ]
            data = "".join(f"data: {json.dumps(event)}\n\n" for event in events).encode()
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    with http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            yield f"http://127.0.0.1:{server.server_port}", upstream_key, handled
        finally:
            server.shutdown()
            thread.join()


@contextlib.contextmanager
def running_cpa(binary, plugins, panel=None, *, bps_proxy="direct"):
    with tempfile.TemporaryDirectory(prefix="cpa-bps-host-") as temp, mock_codex() as upstream:
        upstream_url, upstream_key, handled = upstream
        root = Path(temp)
        auths = root / "auths"
        auths.mkdir()
        fixture = {"type": "codex", "email": "fixture@example.invalid", "expired": "2099-01-01T00:00:00Z",
                   "account_id": IDENTITY["account_id"], "id_token": codex_id_token(), "proxy_url": bps_proxy, "access_token": NATIVE_ACCESS}
        for name, disabled in (("active.json", False), ("disabled.json", True), ("second.json", False)):
            doc = {**fixture, "disabled": disabled}
            if name == "second.json":
                doc.update(account_id=SECOND_IDENTITY["account_id"], id_token=codex_id_token(SECOND_IDENTITY))
            (auths / name).write_text(json.dumps(doc), encoding="utf-8")
        if panel:
            static = root / "static"
            static.mkdir()
            shutil.copyfile(panel, static / "management.html")
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
        key = secrets.token_urlsafe(24)
        app_key = secrets.token_urlsafe(24)
        config = root / "config.yaml"
        config.write_text(f"""host: "127.0.0.1"
port: {port}
auth-dir: {json.dumps(str(auths))}
api-keys:
  - {json.dumps(app_key)}
remote-management:
  allow-remote: false
  secret-key: {json.dumps(key)}
  disable-auto-update-panel: true
logging-to-file: false
routing:
  cooldown:
    transient-error-cooldown-seconds: -1
proxy-url: http://127.0.0.1:1
codex-api-key:
  - api-key: {json.dumps(upstream_key)}
    prefix: native-fixture
    base-url: {json.dumps(upstream_url)}
    proxy-url: direct
    models:
      - name: gpt-5.2
        alias: fixture
plugins:
  enabled: true
  dir: {json.dumps(str(plugins))}
  configs:
    {PLUGIN}:
      enabled: true
      page-size: 1
""", encoding="utf-8")
        base = f"http://127.0.0.1:{port}"
        env = dict(os.environ)
        for name in ("MANAGEMENT_PASSWORD", "GITHUB_TOKEN", "GH_TOKEN", "MANAGEMENT_STATIC_PATH",
                     "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY",
                     "http_proxy", "https_proxy", "all_proxy"):
            env.pop(name, None)
        env["NO_PROXY"] = "127.0.0.1,localhost"
        if panel:
            env["MANAGEMENT_STATIC_PATH"] = str(root / "static")
        log_path = root / "cpa.log"
        with log_path.open("w+", encoding="utf-8") as log:
            process = subprocess.Popen(
                [str(binary), "-config", str(config)], cwd=root, env=env,
                stdout=log, stderr=subprocess.STDOUT,
            )
            try:
                def ready():
                    assert process.poll() is None, "CPA exited during startup"
                    status, _, headers = request(base, "/v8/management/server/server-id", key=key)
                    assert status == 200 and headers.get("X-CPA-VERSION") == CPA_RELEASE
                    assert "file watcher started" in log_path.read_text(encoding="utf-8", errors="replace")
                eventually(ready)
                yield base, key, app_key, auths, handled
            except Exception:
                log.seek(0)
                # Test credentials are generated per process and are never printed.
                print(log.read().replace(key, "[redacted]").replace(app_key, "[redacted]").replace(upstream_key, "[redacted]"))
                raise
            finally:
                process.terminate()
                try:
                    process.wait(timeout=6)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait()


def verify_plugin(base, key, app_key, auths, handled, version):
    def loaded_status(want):
        status, body, headers = request(base, MANAGEMENT + "/status", key=key)
        assert status == 200 and body["version"] == version, (status, body)
        assert body["page_size"] == want, body
        assert body["bps_available"] is False
        assert headers.get("Cache-Control") == "no-store"
    assert request(base, MANAGEMENT + "/accounts")[0] == 401
    assert request(base, MANAGEMENT + "/accounts", key="invalid-fixture-key")[0] == 401
    eventually(lambda: loaded_status(1))
    status, body, headers = request(base, RESOURCE)
    assert status == 200 and b"Codex" in body
    assert "frame-ancestors 'self'" in headers["Content-Security-Policy"]
    assert request(base, RESOURCE.replace("index.html", "settings.html"))[0] == 200
    assert request(base, RESOURCE.replace("index.html", "models.html"))[0] == 200
    assert request(base, MANAGEMENT + "/accounts/detail?auth_index=private")[0] == 401
    assert request(base, MANAGEMENT + "/accounts/routing", method="POST")[0] == 401
    assert request(base, RESOURCE + "/accounts")[0] == 404
    path = MANAGEMENT + "/accounts"
    status, page, _ = request(base, path, key=key)
    assert status == 200 and page["total"] == 3 and page["page_size"] == 1, (status, page)
    assert page["accounts"][0]["name"] == "active.json" and page["accounts"][0]["bps"]["state"] == "unbound", page
    status, page, _ = request(base, path + "?q=DISABLED&status=disabled&page=99", key=key)
    assert status == 200 and page["accounts"][0]["name"] == "disabled.json" and page["accounts"][0]["status"] == "disabled", (status, page)
    assert page["page"] == 1 and page["total"] == 1
    assert request(base, path + "?page_size=101", key=key)[0] == 400

    config_path = MANAGEMENT + "/config"
    status, body, _ = request(base, config_path, key=key, method="PATCH", body={"page-size": 2})
    assert status == 200, (status, body)
    eventually(lambda: loaded_status(2))
    status, body, _ = request(base, config_path, key=key, method="PATCH", body={"page-size": "bad"})
    assert status in (200, 400, 422), (status, body)
    loaded_status(2)
    status, body, _ = request(base, config_path, key=key, method="PATCH", body={"page-size": 3})
    assert status == 200, (status, body)
    eventually(lambda: loaded_status(3))

    def native_stream():
        status, body, headers = request(
            base, "/v1/responses", key=app_key, method="POST",
            body={"model": "native-fixture/fixture", "input": "synthetic prompt", "stream": True},
        )
        assert status == 200 and headers.get_content_type() == "text/event-stream", (status, body)
        assert b"native-stream-fixture" in body and b"response.completed" in body, body

    native_stream()
    (auths / "second.json").unlink()

    def account_removed():
        status, page, _ = request(base, path + "?page=5", key=key)
        assert status == 200 and page["total"] == 2 and page["page"] == 1, (status, page)
    eventually(account_removed)
    bps_key = secrets.token_urlsafe(32)
    settings = {"bps-enabled": True, "bps-api-key-" + "1" * 32: bps_key}
    status, body, _ = request(base, config_path, key=key, method="PATCH", body=settings)
    assert status == 200, (status, body)

    def route_ready():
        status, body, _ = request(base, MANAGEMENT + "/status", key=key)
        assert status == 200 and body["bps_available"] is True
    eventually(route_ready)
    same_name = {"model": "fixture", "input": "synthetic prompt", "stream": True}
    status, body, _ = request(base, "/v1/responses", key=app_key, method="POST", body=same_name)
    assert status == 200 and b"native-stream-fixture" in body, (status, body)
    status, body, _ = request(base, "/v1/responses", key=bps_key, method="POST", body=same_name)
    assert status == 503 and "bps_provider_unavailable" in json.dumps(body), (status, body)
    status, body, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                              body={**same_name, "model": "unsupported"})
    assert status == 400 and body["error"]["code"] == "model_not_found", (status, body)
    assert request(base, MANAGEMENT + "/bps/start", key=bps_key, method="POST",
                   body={"auth_index": "fixture"})[0] == 401
    original = {file.name: file.read_bytes() for file in auths.glob("*.json")}
    status, body, _ = request(base, config_path, key=key, method="PATCH", body={"enabled": False})
    assert status == 200, (status, body)

    def disabled():
        assert request(base, MANAGEMENT + "/status", key=key)[0] == 404
        assert request(base, RESOURCE)[0] == 404
    eventually(disabled)
    native_stream()
    # A bodyless request avoids a Windows TCP reset when CPA rejects before reading a POST body.
    assert request(base, "/v1/models", key=bps_key)[0] == 401
    assert handled == ["gpt-5.2", "gpt-5.2", "gpt-5.2"], handled
    assert {file.name: file.read_bytes() for file in auths.glob("*.json")} == original



def verify_client_websocket(base, key, between_turns=lambda: None):
    address = urlsplit(base)
    with socket.create_connection((address.hostname, address.port), timeout=10) as client, client.makefile("rb") as wire:
        challenge = base64.b64encode(secrets.token_bytes(16)).decode()
        client.sendall((f"GET /v1/responses HTTP/1.1\r\nHost: {address.netloc}\r\n"
                        "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\n"
                        f"Sec-WebSocket-Key: {challenge}\r\nAuthorization: Bearer {key}\r\n\r\n").encode())
        status = wire.readline()
        assert status.startswith(b"HTTP/1.1 101 "), status
        while (header := wire.readline()) != b"\r\n":
            assert header, "WebSocket upgrade ended before the headers"

        def turn(payload):
            encoded = json.dumps(payload).encode()
            size = (bytes([0x80 | len(encoded)]) if len(encoded) < 126
                    else b"\xfe" + struct.pack(">H", len(encoded)))
            mask = secrets.token_bytes(4)
            client.sendall(b"\x81" + size + mask + bytes(byte ^ mask[i % 4] for i, byte in enumerate(encoded)))
            text = []
            for _ in range(20):
                frame = wire.read(2)
                assert len(frame) == 2 and frame[0] == 0x81 and not frame[1] & 0x80, frame
                length = frame[1]
                if length == 126:
                    length = struct.unpack(">H", wire.read(2))[0]
                elif length == 127:
                    length = struct.unpack(">Q", wire.read(8))[0]
                event = json.loads(wire.read(length))
                assert event["type"] != "error", event
                if event["type"] == "response.output_text.delta":
                    text.append(event["delta"])
                if event["type"] == "response.completed":
                    assert "".join(text) == "bps-stream-fixture", event
                    return event["response"]["id"]
            raise AssertionError("Responses WebSocket never completed")

        first = turn({"type": "response.create", "model": "fixture", "include": ["reasoning.encrypted_content"],
                      "input": [{"type": "message", "role": "user", "content": "websocket first turn"}]})
        between_turns()
        turn({"type": "response.create", "previous_response_id": first,
              "input": [{"type": "message", "role": "user", "content": "websocket continuation"}]})


def verify_compatibility(base, bps_key, app_key, upstream_frames):
    def post(path, body, key=bps_key):
        return request(base, path, key=key, method="POST", body={"model": "fixture", **body})

    path = "/v1/chat/completions"
    chat = {"messages": [{"role": "user", "content": "chat fixture"}]}
    status, body, _ = post(path, chat)
    assert status == 200 and body["object"] == "chat.completion" and body["model"] == "fixture", (status, body)
    assert body["choices"][0]["message"]["content"] == "bps-stream-fixture", body
    status, body, _ = post(path, {**chat, "stream": True})
    assert status == 200 and b"chat.completion.chunk" in body and b"bps-stream-fixture" in body, (status, body)
    assert b'"finish_reason":"stop"' in body and b"data: [DONE]" in body and b"resp_bps_fixture" in body, body
    native_count = len(upstream_frames)
    status, body, _ = post(path, {**chat, "stream": True}, app_key)
    assert status == 200 and b"native-stream-fixture" in body and len(upstream_frames) == native_count, (status, body)
    tools = [{"type": "function", "function": {"name": "lookup", "parameters": {"type": "object"}}}]
    messages = [{"role": "user", "content": "function fixture"}]
    status, body, _ = post(path, {"messages": messages, "tools": tools})
    assert status == 200 and body["choices"][0]["finish_reason"] == "tool_calls", (status, body)
    [call] = body["choices"][0]["message"]["tool_calls"]
    assert call["id"] == "call_fixture" and call["function"]["name"] == "lookup", call
    status, body, _ = post(path, {"messages": [*messages, {"role": "assistant", "tool_calls": [call]},
                                              {"role": "tool", "tool_call_id": call["id"], "content": "lookup result"}],
                                   "tools": tools})
    assert status == 200 and body["choices"][0]["message"]["content"] == "used lookup result", (status, body)

    image = {"url": "https://images.example/fixture.png", "detail": "high"}
    status, body, _ = post(path, {"messages": [{"role": "user", "content": [
        {"type": "text", "text": "image fixture"}, {"type": "image_url", "image_url": image}]}]})
    assert status == 200, (status, body)

    path = "/v1/responses"
    status, body, _ = post(path, {"input": "reasoning fixture", "include": ["reasoning.encrypted_content"]})
    assert status == 200 and body["output"][0]["encrypted_content"] == "opaque-fixture", (status, body)
    status, replayed, _ = post(path, {"input": [body["output"][0], {"role": "user", "content": "encrypted history fixture"}]})
    assert status == 200 and replayed["status"] == "completed", (status, replayed)

    for kind, prompt in (("custom", "custom tool fixture"), ("function", "namespace fixture")):
        tools = [{"type": "namespace", "name": "demo", "tools": [{"type": kind, "name": "lookup"}]}]
        status, stream, _ = post(path, {"input": prompt, "tools": tools, "stream": True})
        assert status == 200 and b"run_officejs" not in stream, (status, stream)
        events = [json.loads(line[6:]) for line in stream.splitlines() if line.startswith(b"data: {")]
        call = events[-1]["response"]["output"][0]
        assert call["namespace"] == "demo" and call["name"] == "lookup", events
        if kind == "custom":
            assert call["type"] == "custom_tool_call" and call["input"] == "line one\nline two", events
            assert events[1]["type"] == "response.custom_tool_call_input.delta", events
        else:
            assert call["type"] == "function_call" and json.loads(call["arguments"]) == {"key": "example"}, events
        result = {"type": call["type"] + "_output", "call_id": call["call_id"], "output": "tool result"}
        status, body, _ = post(path, {"input": [{"role": "user", "content": prompt}, call, result], "tools": tools})
        assert status == 200 and body["status"] == "completed", (status, body)

    schema = {"type": "object", "properties": {"ok": {"type": "boolean"}}, "required": ["ok"], "additionalProperties": False}
    fmt = {"format": {"type": "json_schema", "name": "result", "schema": schema, "strict": True}}
    status, body, _ = post(path, {"input": "valid json fixture", "text": fmt, "stream": True})
    assert status == 200 and b"response.completed" in body, (status, body)
    status, body, _ = post(path, {"input": "invalid json fixture", "text": fmt})
    assert status == 502 and "requested JSON format" in str(body), (status, body)
    status, body, _ = post(path, {"input": "different json fixture", "text": fmt, "stream": True})
    assert status == 502 and "output_text.delta" not in str(body), (status, body)
    status, body, _ = post("/v1/chat/completions", {"messages": [{"role": "user", "content": "valid json fixture"}],
                                                  "response_format": {"type": "json_object"}})
    assert status == 200 and json.loads(body["choices"][0]["message"]["content"]) == {"ok": True}, (status, body)
    verify_client_websocket(base, bps_key)


def verify_bps_oauth(base, management_key, app_key, upstream_frames, mismatch, tls_cert, canceled, selected_identity, auths):
    bps_key = secrets.token_urlsafe(32)
    config = {
        "bps-enabled": True, "bps-api-key-" + "2" * 32: bps_key,
        "bps-ca-file": str(tls_cert),
    }
    assert request(base, MANAGEMENT + "/config", key=management_key, method="PATCH", body=config)[0] == 200

    def configured():
        assert request(base, MANAGEMENT + "/status", key=management_key)[1]["bps_available"]
    eventually(configured)
    status, data, _ = request(base, "/v8/management/credentials", key=management_key)
    assert status == 200, data
    files = data["files"]
    index = next(f["auth_index"] for f in files if f["name"] == "active.json")
    second = next(f["auth_index"] for f in files if f["name"] == "second.json")

    def auth(path, selected=index, **body):
        return request(base, MANAGEMENT + "/bps/" + path, key=management_key,
                       method="POST", body={"auth_index": selected, **body})

    def browser_auth(selected):
        status, login, _ = auth("browser/start", selected)
        params = parse_qs(urlsplit(login["authorization_url"]).query)
        assert status == 200 and params["redirect_uri"] == [BROWSER_REDIRECT]
        assert auth("browser/finish", selected, login=login["state"], callback_url=BROWSER_REDIRECT + "?code=x&state=wrong")[0] == 400
        redirect = BROWSER_REDIRECT + "?" + urlencode({"code": "browser-fixture-code", "state": login["state"]})
        assert auth("browser/finish", selected, login=login["state"], callback_url=redirect)[0] == 200
        assert auth("browser/finish", selected, login=login["state"], callback_url=redirect)[0] == 404

    def wait_for_automatic_models(selected):
        def available():
            status, candidates, _ = request(base, MANAGEMENT + "/models?auth_index=" + selected, key=management_key)
            assert status == 200 and candidates["catalog"], (status, candidates)
            assert candidates["catalog"]["models"][0]["id"] == "fixture", candidates
        eventually(available)

    def details(selected):
        status, result, _ = request(base, MANAGEMENT + "/accounts/detail?auth_index=" + selected, key=management_key)
        assert status == 200 and "access_token" not in json.dumps(result), (status, result)
        return result

    def routing(**fields):
        return request(base, MANAGEMENT + "/accounts/routing", key=management_key,
                       method="POST", body={"auth_index": index, **fields})

    status, login, _ = auth("start")
    assert status == 200 and login["user_code"] == "TEST-CODE", (status, login)
    assert auth("poll", login=login["login"])[1]["status"] == "pending"
    time.sleep(login["interval"])
    mismatch.set()
    assert auth("poll", login=login["login"])[0] == 403
    mismatch.clear()
    status, login, _ = auth("start")
    assert status == 200
    time.sleep(login["interval"])
    status, result, _ = auth("poll", login=login["login"])
    assert status == 200 and result["status"] == "bound" and not result["enabled"], (status, result)
    browser_auth(index)
    wait_for_automatic_models(index)
    status, combined, _ = request(base, MANAGEMENT + "/models", key=management_key)
    assert status == 200 and combined["models"][0]["accounts"] == 1 and combined["synced_accounts"] == 1, combined
    assert routing(priority=3, weight=1_000_001)[0] == 400
    [bps_file] = auths.glob("cpa-bps-*.json")
    old_doc = json.loads(bps_file.read_text(encoding="utf-8"))
    bps_file.write_text(json.dumps({**old_doc, "priority": "9", "weight": 23}), encoding="utf-8")
    assert details(index)["bps"]["priority"] == 9 and details(index)["bps"]["weight"] == 23
    assert auth("toggle", enabled=False)[0] == 200
    persisted = json.loads(bps_file.read_text(encoding="utf-8"))
    assert persisted["priority"] == "9" and persisted["weight"] == 23
    assert routing(priority=-4, weight=13)[1] == {"priority": -4, "weight": 13}

    def routing_loaded():
        status, files, _ = request(base, "/v8/management/credentials", key=management_key)
        current = next(item for item in files["files"] if item["name"] == bps_file.name)
        assert status == 200 and (current.get("priority"), current.get("weight")) == (-4, 13), current
    eventually(routing_loaded)
    assert routing(priority=None)[1] == {"priority": None, "weight": 13}
    assert "priority" not in json.loads(bps_file.read_text(encoding="utf-8"))
    assert "bps-models" not in request(base, MANAGEMENT + "/config", key=management_key)[1]
    text = {"model": "fixture", "input": "synthetic prompt", "stream": True}
    assert request(base, "/v1/responses", key=bps_key, method="POST", body=text)[0] == 503

    def enabled():
        status, result, _ = auth("toggle", enabled=True)
        assert status == 200, (status, result)
    eventually(enabled)
    assert details(index)["bps"]["weight"] == 13
    assert auth("toggle", enabled=False)[0] == 200
    eventually(enabled)
    assert details(index)["bps"]["weight"] == 13
    def bps_response():
        status, body, _ = request(base, "/v1/responses", key=bps_key, method="POST", body=text)
        assert status == 200 and b"bps-stream-fixture" in body and b"response.completed" in body, (status, body)
    eventually(bps_response)

    def request_recorded():
        detail = details(index)
        records = detail["bps"]["requests"]
        assert records["success"] >= 1 and any(item["success"] > 0 for item in records["recent_requests"]), records
        assert detail["native"]["name"] == "active.json"
    eventually(request_recorded)
    status, catalog, _ = request(base, "/v1/models", key=bps_key)
    assert status == 200 and [m["id"] for m in catalog["data"]] == ["fixture"], (status, catalog)
    status, catalog, _ = request(base, "/v1/models", key=app_key)
    assert status == 200 and all(not m["id"].startswith("cpa-bps/") for m in catalog["data"])
    status, obj, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                             body={**text, "stream": False})
    assert status == 200 and obj["id"] == "resp_bps_fixture", (status, obj)
    status, _, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                           body={**text, "tools": [{"type": "web_search"}]})
    assert status == 400 and len(upstream_frames) == 2
    status, body, _ = request(base, "/v1/responses", key=app_key, method="POST", body=text)
    assert status == 200 and b"native-stream-fixture" in body and len(upstream_frames) == 2
    functions = {**text, "input": "function fixture", "tool_choice": "auto", "parallel_tool_calls": False,
                 "tools": [{"type": "function", "name": "lookup", "parameters": {"type": "object"}}]}
    status, events, _ = request(base, "/v1/responses", key=bps_key, method="POST", body=functions)
    assert status == 200 and b"run_officejs" not in events, (status, events)
    events = [json.loads(line[6:]) for line in events.splitlines() if line.startswith(b"data: {")]
    assert [event["type"] for event in events] == ["response.output_item.added", "response.function_call_arguments.delta",
                                                   "response.function_call_arguments.done", "response.output_item.done",
                                                   "response.completed"], events
    assert [event["sequence_number"] for event in events] == list(range(len(events))), events
    call = events[-1]["response"]["output"][0]
    assert call == events[-2]["item"] and call["name"] == "lookup" and call["call_id"] == "call_fixture"
    assert json.loads(call["arguments"]) == {"key": "example"}
    history = [{"role": "user", "content": "function fixture"}, call,
               {"type": "function_call_output", "call_id": call["call_id"], "output": "lookup result"}]
    status, obj, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                             body={**functions, "stream": False, "input": history})
    assert status == 200 and obj["output"][0]["content"][0]["text"] == "used lookup result", (status, obj)
    # Drop the client TCP connection after one emitted delta. The loopback
    # upstream observes its transport closing through the CPA host callback.
    addr = urlsplit(base)
    payload = json.dumps({**text, "input": "cancellation fixture"}).encode()
    with socket.create_connection((addr.hostname, addr.port), timeout=5) as client:
        headers = (f"POST /v1/responses HTTP/1.1\r\nHost: {addr.netloc}\r\n"
                   f"Authorization: Bearer {bps_key}\r\nContent-Type: application/json\r\n"
                   f"Content-Length: {len(payload)}\r\n\r\n").encode()
        client.sendall(headers + payload)
        data = b""
        while b"cancel-ready" not in data:
            part = client.recv(4096)
            assert part and len(data) < 16384, data
            data += part
        client.shutdown(socket.SHUT_RDWR)
    assert canceled.wait(7), "CPA client cancellation did not close the BPS connection"
    status, _, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                           body={**functions, "stream": False, "input": "invalid function fixture"})
    assert status == 502, status
    verify_compatibility(base, bps_key, app_key, upstream_frames)
    mappings = {"bps-model-mappings": {"fixture-alias": "fixture"}, "bps-effort-mappings": {"xhigh": "high"}}
    assert request(base, MANAGEMENT + "/config", key=management_key, method="PATCH", body=mappings)[0] == 200

    def mapping_ready():
        status, models, _ = request(base, "/v1/models", key=bps_key)
        assert status == 200 and {item["id"] for item in models["data"]} == {"fixture", "fixture-alias"}, models
    eventually(mapping_ready)
    status, models, _ = request(base, "/v1/models?client_version=0.164.0", key=bps_key)
    assert status == 200 and {item["slug"] for item in models["models"]} == {"fixture", "fixture-alias"}, models
    status, body, _ = request(base, "/v1/responses", key=bps_key, method="POST",
                              body={**text, "model": "fixture-alias", "reasoning": {"effort": "xhigh"}})
    assert status == 200 and upstream_frames[-1]["model"] == "fixture" and upstream_frames[-1]["reasoning_effort"] == "high", body

    selected_identity.update(SECOND_IDENTITY)
    browser_auth(second)
    wait_for_automatic_models(second)
    assert auth("toggle", second, enabled=True)[0] == 200
    assert auth("toggle", second, enabled=False)[0] == 200

    def switch_account():
        assert auth("toggle", enabled=False)[0] == 200
        assert auth("toggle", second, enabled=True)[0] == 200
    verify_client_websocket(base, bps_key, switch_account)
    first, followup = upstream_frames[-2:]
    assert first["fixture_account"] == IDENTITY["account_id"] and followup["fixture_account"] == SECOND_IDENTITY["account_id"]
    assert any("websocket first turn" in str(item) for item in followup["input"])
    assert auth("unbind", second)[0] == 200
    assert auth("toggle", enabled=False)[0] == 200
    (auths / "active.json").unlink()

    def credential_cleared():
        status, page, _ = request(base, MANAGEMENT + "/accounts", key=management_key)
        assert status == 200 and page["total"] == 2
        entries = [json.loads(path.read_text(encoding="utf-8")) for path in auths.glob("cpa-bps-*.json")]
        assert len(entries) == 2 and all(entry["disabled"] and not entry.get("access_token") for entry in entries)
    eventually(credential_cleared)
    print("CPA dedicated Key, PKCE, mock BPS SSE, Chat, Responses WebSocket replay, tools, images, structured output and cleanup verified")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--cpa", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--plugins", type=lambda p: Path(p).resolve(), required=True)
    parser.add_argument("--version", required=True)
    parser.add_argument("--panel", type=lambda p: Path(p).resolve())
    parser.add_argument("--browser", action="store_true")
    parser.add_argument("--mock-bps", action="store_true")
    args = parser.parse_args()
    if args.browser and not args.panel:
        parser.error("--browser requires --panel")
    with running_cpa(args.cpa, args.plugins, args.panel) as (base, key, app_key, auths, handled):
        if args.browser:
            env = {
                **os.environ, "CPA_TEST_BASE": base, "CPA_TEST_MANAGEMENT_KEY": key
            }
            subprocess.run(["npm" + (".cmd" if os.name == "nt" else ""), "run", "test:browser"],
                           env=env, check=True)
        verify_plugin(base, key, app_key, auths, handled, args.version)
    if args.mock_bps:
        with tempfile.TemporaryDirectory() as temp, mock_bps(temp) as (proxy, frames, mismatch, tls_cert, canceled, selected_identity):
            with running_cpa(args.cpa, args.plugins, bps_proxy=proxy) as (base, key, app_key, auths, _):
                verify_bps_oauth(base, key, app_key, frames, mismatch, tls_cert, canceled, selected_identity, auths)
    print(f"CPA {CPA_RELEASE}: plugin {args.version} loaded, paged and reconfigured successfully")


if __name__ == "__main__":
    main()
