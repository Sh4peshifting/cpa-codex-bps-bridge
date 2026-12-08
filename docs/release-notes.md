# CPA Codex BPS Bridge

Requires CLIProxyAPI v8.1.15 with native plugin support. A dedicated CPA key
routes supported Codex model names through BPS. Ordinary CPA keys retain
CPA's native routing.

## Changes in v0.3.0

- Guide first-run setup from account authorization through an SSE test.
  New installations use the built-in device authorization preset.
- Add browser OAuth with PKCE for registered custom clients. Custom
  configurations can continue to use signed JWTs or token introspection.
- Add Chat Completions, Responses WebSocket sessions, and structured JSON
  output. Expand support for HTTPS images and serial client tools.

CI exercises the flows with local OAuth and BPS fixtures. Live access
requires service-approved clients and account permissions. See the full
[client compatibility notes](https://github.com/bul1horn/cpa-codex-bps-bridge/blob/v0.3.0/README.md#客户端兼容性).

Native ZIPs cover Linux, Windows, and macOS on amd64 and arm64. Verify
each ZIP against checksums.txt before installing. See the
[installation, upgrade and removal instructions](https://github.com/bul1horn/cpa-codex-bps-bridge/blob/v0.3.0/docs/operations.md).
