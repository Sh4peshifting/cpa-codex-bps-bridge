# CPA Codex BPS Bridge

The bridge provides an independent BPS provider for CLIProxyAPI v8.1.15. The
dedicated CPA caller key selects BPS for supported model names. Existing
Codex model names are accepted for HTTP Responses requests.

- Includes independent device authorization, identity binding, text Responses
  and client function calls with text results over an approved BPS WebSocket transport.
- Tested with mock OAuth and WebSocket services. Live upstream access
  requires a service-approved client, endpoint and account permissions.
- Adds guided first-run setup in the CPA management panel, including
  device-flow presets, a dedicated CPA key, and configuration verification.
- Verifies BPS JWT signatures with trusted JWKS and supports token
  introspection. Authorization checks the account, user, and workspace.
- Device-flow presets require service-approved OAuth and BPS configuration.
- Native packages cover Linux, Windows, and macOS on amd64 and arm64.
  Each archive includes the plugin library, LICENSE and NOTICE. Verify
  every archive against `checksums.txt`.
- See [installation, upgrade and removal](https://github.com/Sh4peshifting/cpa-codex-bps-bridge/blob/HEAD/docs/operations.md).
